#include "media/media_session.h"

#include <windows.h>
#include <d3d10_1.h>
#include <d3d11.h>
#include <dxgi.h>
#include <mfapi.h>
#include <wrl/client.h>

#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Graphics.Capture.h>
#include <winrt/Windows.Graphics.DirectX.Direct3D11.h>
#include <winrt/Windows.Graphics.DirectX.h>
#include <winrt/Windows.Graphics.h>
#include <windows.graphics.capture.interop.h>
#include <windows.graphics.directx.direct3d11.interop.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstring>
#include <future>
#include <iterator>
#include <mutex>
#include <thread>
#include <vector>

#include "ipc/frame.h"
#include "media/convert.h"
#include "media/image_tap.h"
#include "media/mf_encoder.h"
#include "version.h"
#include "win/win_util.h"

namespace ocu::media {

using Microsoft::WRL::ComPtr;

namespace {

namespace winrt_capture = winrt::Windows::Graphics::Capture;
namespace winrt_dx = winrt::Windows::Graphics::DirectX;
namespace winrt_d3d = winrt::Windows::Graphics::DirectX::Direct3D11;

struct InitOutcome {
    bool ok = false;
    std::string encoder;
    std::string reason;
    std::string message;
};

struct D3dBundle {
    ComPtr<ID3D11Device> device;
    ComPtr<ID3D11DeviceContext> context;
};

HRESULT CreateD3d11Device(D3dBundle& out) {
    const D3D_FEATURE_LEVEL levels[] = {D3D_FEATURE_LEVEL_11_1, D3D_FEATURE_LEVEL_11_0,
                                        D3D_FEATURE_LEVEL_10_1, D3D_FEATURE_LEVEL_10_0};
    D3D_FEATURE_LEVEL obtained{};
    UINT flags = D3D11_CREATE_DEVICE_BGRA_SUPPORT | D3D11_CREATE_DEVICE_VIDEO_SUPPORT;
    HRESULT hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels,
                                   static_cast<UINT>(std::size(levels)), D3D11_SDK_VERSION,
                                   out.device.GetAddressOf(), &obtained, out.context.GetAddressOf());
    if (FAILED(hr)) {
        flags = D3D11_CREATE_DEVICE_BGRA_SUPPORT;
        hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, flags, levels,
                               static_cast<UINT>(std::size(levels)), D3D11_SDK_VERSION,
                               out.device.GetAddressOf(), &obtained, out.context.GetAddressOf());
    }
    if (SUCCEEDED(hr) && out.device) {
        ComPtr<ID3D10Multithread> mt;
        if (SUCCEEDED(out.device.As(&mt)) && mt) mt->SetMultithreadProtected(TRUE);
    }
    return hr;
}

winrt::com_ptr<ID3D11Texture2D> TextureFromSurface(
    const winrt_d3d::IDirect3DSurface& surface) {
    auto access = surface.as<::Windows::Graphics::DirectX::Direct3D11::IDirect3DDxgiInterfaceAccess>();
    winrt::com_ptr<ID3D11Texture2D> texture;
    winrt::check_hresult(
        access->GetInterface(__uuidof(ID3D11Texture2D), texture.put_void()));
    return texture;
}

winrt_d3d::IDirect3DDevice CreateWinrtDevice(IDXGIDevice* dxgiDevice) {
    winrt::com_ptr<IInspectable> inspectable;
    winrt::check_hresult(
        CreateDirect3D11DeviceFromDXGIDevice(dxgiDevice, inspectable.put()));
    return inspectable.as<winrt_d3d::IDirect3DDevice>();
}

}  // namespace

struct MediaSession::Impl {
    explicit Impl(SessionCallbacks cb) : callbacks(std::move(cb)) {}

    SessionCallbacks callbacks;
    SampleQueue queue{8, 16u * 1024 * 1024};
    MfH264Encoder encoder;

    std::atomic<bool> stop{false};
    std::atomic<bool> streaming{false};
    std::atomic<bool> interruptNotified{false};
    std::atomic<bool> requestKeyframe{true};
    std::atomic<int> pendingBitrateKbps{0};
    std::atomic<uint64_t> baseQpcUs{0};

    int outWidth = 0;
    int outHeight = 0;
    int sourceWidth = 0;
    int sourceHeight = 0;
    int fps = kFpsMax;
    int bitrateKbps = kDefaultBitrateKbps;
    int maxLongEdge = kMaxLongEdge;

    // Cost-control option state. Written by Start/Feedback/Configure on the
    // control thread, read by the capture thread and Status().
    std::atomic<int> requestedFps{kFpsMax};
    std::atomic<int> maxFps{kMaxFpsDefault};
    std::atomic<int> requestedMaxFps{kMaxFpsDefault};
    std::atomic<int> scalePercent{kScalePercentDefault};
    std::atomic<int> requestedScalePercent{kScalePercentDefault};
    std::atomic<int> bitrateKbpsAtomic{kDefaultBitrateKbps};
    std::atomic<int> requestedBitrateKbps{kDefaultBitrateKbps};
    std::atomic<int> measuredFps{0};
    std::atomic<uint64_t> skippedFpsFrames{0};
    std::atomic<bool> imageTapEnabled{false};
    std::atomic<int> bufferMinFps{kBufferMinFpsDefault};
    std::atomic<int> imageTapQuality{kImageTapDefaultQuality};
    std::atomic<int> imageTapMaxBytes{static_cast<int>(kImageTapDefaultMaxBytes)};
    mutable std::mutex imageTapMutex;
    ImageTap* imageTapPtr = nullptr;

    std::thread captureThread;
    std::thread writerThread;
    std::thread monitorThread;
    std::atomic<bool> captureStarted{false};
    std::atomic<bool> writerStarted{false};

    // Latest WGC frame handed from FrameArrived callback to the capture thread.
    std::mutex frameMutex;
    std::condition_variable frameCv;
    winrt_capture::Direct3D11CaptureFrame latestFrame{nullptr};
    uint64_t latestFrameArrivalUs = 0;

    std::mutex stopMutex;
    std::condition_variable stopCv;

    void NotifyInterrupted(const std::string& reason, const std::string& message) {
        bool expected = false;
        if (!interruptNotified.compare_exchange_strong(expected, true)) return;
        stop.store(true);
        streaming.store(false);
        queue.Close();
        {
            std::lock_guard<std::mutex> lock(frameMutex);
            (void)lock;
        }
        frameCv.notify_all();
        stopCv.notify_all();
        if (callbacks.onInterrupted) callbacks.onInterrupted(reason, message);
    }

    void OnFrameArrived(const winrt_capture::Direct3D11CaptureFramePool& sender) {
        try {
            auto frame = sender.TryGetNextFrame();
            if (!frame) return;
            const uint64_t now = win::QpcNowUs();
            {
                std::lock_guard<std::mutex> lock(frameMutex);
                // Replacing the previous unprocessed frame drops it (WGC layer drop).
                latestFrame = frame;
                latestFrameArrivalUs = now;
            }
            frameCv.notify_one();
        } catch (...) {
            // Never throw out of a WinRT event handler.
        }
    }

    void WriterMain();
    void CaptureMain(std::promise<InitOutcome> promise);
    void MonitorMain();
};

void MediaSession::Impl::WriterMain() {
    EncodedSample sample;
    while (queue.Pop(sample)) {
        sample.droppedFrames = queue.DroppedTotal();
        if (!callbacks.sendSample || !callbacks.sendSample(sample)) {
            if (callbacks.onMediaPipeFailed) callbacks.onMediaPipeFailed();
            break;
        }
    }
}

void MediaSession::Impl::MonitorMain() {
    RECT lastRect{};
    HMONITOR lastMonitor = win::PrimaryMonitor(&lastRect);
    for (;;) {
        {
            std::unique_lock<std::mutex> lock(stopMutex);
            if (stopCv.wait_for(lock, std::chrono::milliseconds(300),
                                [&]() { return stop.load(); })) {
                break;
            }
        }
        if (stop.load() || !streaming.load()) break;

        std::string desktopName;
        if (!win::IsInteractiveDesktop(&desktopName)) {
            std::string reason = "session_locked";
            std::string message = "interactive input desktop is unavailable";
            if (!desktopName.empty() && _stricmp(desktopName.c_str(), "Default") != 0) {
                // A non-Default input desktop on a valid handle indicates the
                // secure desktop (UAC/logon); otherwise treat as lock/session switch.
                reason = "secure_desktop";
                message = "input desktop is not the interactive Default desktop";
            }
            NotifyInterrupted(reason, message);
            break;
        }

        RECT rect{};
        HMONITOR monitor = win::PrimaryMonitor(&rect);
        if (monitor == nullptr) {
            NotifyInterrupted("display_lost", "primary monitor is unavailable");
            break;
        }
        if (monitor != lastMonitor || rect.left != lastRect.left || rect.top != lastRect.top ||
            rect.right != lastRect.right || rect.bottom != lastRect.bottom) {
            NotifyInterrupted("display_changed", "primary monitor geometry changed");
            break;
        }
    }
}

void MediaSession::Impl::CaptureMain(std::promise<InitOutcome> promise) {
    InitOutcome outcome;
    auto finishInit = [&](bool ok) {
        outcome.ok = ok;
        promise.set_value(outcome);
    };

    try {
        winrt::init_apartment(winrt::apartment_type::multi_threaded);
    } catch (const winrt::hresult_error& e) {
        outcome.reason = "com_init_failed";
        outcome.message = win::FormatWinError(e.code(), "WinRT MTA initialization failed");
        finishInit(false);
        return;
    }

    std::shared_ptr<ImageTap> imageTap;

    auto cleanupThread = [&]() {
        streaming.store(false);
        {
            std::lock_guard<std::mutex> lock(imageTapMutex);
            imageTapPtr = nullptr;
        }
        if (imageTap) {
            imageTap->Stop();
            imageTap.reset();
        }
        {
            std::lock_guard<std::mutex> lock(frameMutex);
            if (latestFrame) {
                try {
                    latestFrame.Close();
                } catch (...) {
                }
                latestFrame = nullptr;
            }
        }
        encoder.Shutdown();
    };

    winrt_capture::Direct3D11CaptureFramePool framePool{nullptr};
    winrt_capture::GraphicsCaptureSession captureSession{nullptr};
    winrt_capture::GraphicsCaptureItem item{nullptr};
    winrt::event_token frameToken{};
    bool frameHandlerRegistered = false;

    try {
        const std::string snapshotBefore = "capture_init";
        (void)snapshotBefore;

        D3dBundle d3d;
        HRESULT hr = CreateD3d11Device(d3d);
        if (FAILED(hr) || !d3d.device || !d3d.context) {
            outcome.reason = "d3d_device_failed";
            outcome.message = win::FormatWinError(hr, "D3D11CreateDevice");
            cleanupThread();
            finishInit(false);
            return;
        }

        bool wgcSupported = false;
        try {
            wgcSupported = winrt_capture::GraphicsCaptureSession::IsSupported();
        } catch (...) {
            wgcSupported = false;
        }
        if (!wgcSupported) {
            outcome.reason = "wgc_unsupported";
            outcome.message = "Windows.Graphics.Capture is not supported on this system";
            cleanupThread();
            finishInit(false);
            return;
        }

        std::string desktopName;
        if (!win::IsInteractiveDesktop(&desktopName)) {
            outcome.reason = "not_interactive_session";
            outcome.message = "capture requires an interactive Default desktop";
            cleanupThread();
            finishInit(false);
            return;
        }

        RECT monitorRect{};
        HMONITOR monitor = win::PrimaryMonitor(&monitorRect);
        if (monitor == nullptr) {
            outcome.reason = "primary_monitor_unavailable";
            outcome.message = "no primary monitor found";
            cleanupThread();
            finishInit(false);
            return;
        }
        const int srcWidth = monitorRect.right - monitorRect.left;
        const int srcHeight = monitorRect.bottom - monitorRect.top;
        if (srcWidth <= 0 || srcHeight <= 0) {
            outcome.reason = "primary_monitor_unavailable";
            outcome.message = "primary monitor has invalid dimensions";
            cleanupThread();
            finishInit(false);
            return;
        }

        sourceWidth = srcWidth;
        sourceHeight = srcHeight;
        const PixelSize outSize =
            ComputeOutputSize(srcWidth, srcHeight, scalePercent.load(std::memory_order_acquire),
                              maxLongEdge);
        if (outSize.width <= 0 || outSize.height <= 0) {
            outcome.reason = "invalid_output_size";
            outcome.message = "could not compute encoder output size";
            cleanupThread();
            finishInit(false);
            return;
        }
        outWidth = outSize.width;
        outHeight = outSize.height;

        if (imageTapEnabled.load(std::memory_order_acquire)) {
            UINT dpi = 96;
            dpi = GetDpiForSystem();
            if (dpi == 0) dpi = 96;
            ImageTapOptions tapOptions;
            tapOptions.sourceWidth = srcWidth;
            tapOptions.sourceHeight = srcHeight;
            tapOptions.imageWidth = outWidth;
            tapOptions.imageHeight = outHeight;
            tapOptions.scalePercent = scalePercent.load(std::memory_order_acquire);
            tapOptions.quality = imageTapQuality.load(std::memory_order_acquire);
            tapOptions.maxImageBytes = static_cast<size_t>(imageTapMaxBytes.load(std::memory_order_acquire));
            tapOptions.maxFps = maxFps.load(std::memory_order_acquire);
            tapOptions.bufferMinFps = bufferMinFps.load(std::memory_order_acquire);
            tapOptions.geometryRevision = 1;
            tapOptions.monitorLeft = monitorRect.left;
            tapOptions.monitorTop = monitorRect.top;
            tapOptions.monitorRight = monitorRect.right;
            tapOptions.monitorBottom = monitorRect.bottom;
            tapOptions.dpi = dpi;
            auto tap = std::make_shared<ImageTap>(
                tapOptions,
                [this](const ipc::ImageHeader& header, const std::vector<uint8_t>& jpeg) {
                    if (!callbacks.sendImage) return false;
                    return callbacks.sendImage(header, jpeg);
                });
            std::string tapErrReason;
            std::string tapErrMessage;
            if (!tap->Start(tapErrReason, tapErrMessage)) {
                outcome.reason = tapErrReason.empty() ? "image_tap_unavailable" : tapErrReason;
                outcome.message = tapErrMessage.empty() ? "image tap initialization failed" : tapErrMessage;
                cleanupThread();
                finishInit(false);
                return;
            }
            imageTap = std::move(tap);
            {
                std::lock_guard<std::mutex> lock(imageTapMutex);
                imageTapPtr = imageTap.get();
            }
        }

        // Encoder: try hardware first, then fall back to the software MFT.
        // MFStartup is invoked only here (after capture.start).
        std::string hwErr;
        bool encoderReady = encoder.Initialize(true, outWidth, outHeight, fps, bitrateKbps,
                                               d3d.device.Get(), hwErr);
        if (!encoderReady) {
            std::string swErr;
            encoderReady = encoder.Initialize(false, outWidth, outHeight, fps, bitrateKbps,
                                              d3d.device.Get(), swErr);
            if (!encoderReady) {
                outcome.reason = "no_h264_encoder";
                outcome.message = "H.264 encoder initialization failed (hw: " + hwErr +
                                  "; sw: " + swErr + ")";
                cleanupThread();
                finishInit(false);
                return;
            }
        }
        outcome.encoder = encoder.hardware() ? "h264_hw" : "h264_sw";

        ComPtr<IDXGIDevice> dxgiDevice;
        hr = d3d.device.As(&dxgiDevice);
        if (FAILED(hr) || !dxgiDevice) {
            outcome.reason = "d3d_device_failed";
            outcome.message = win::FormatWinError(hr, "QueryInterface(IDXGIDevice)");
            cleanupThread();
            finishInit(false);
            return;
        }
        winrt_d3d::IDirect3DDevice winrtDevice = CreateWinrtDevice(dxgiDevice.Get());

        auto interop = winrt::get_activation_factory<
            winrt_capture::GraphicsCaptureItem, IGraphicsCaptureItemInterop>();
        hr = interop->CreateForMonitor(
            monitor, __uuidof(ABI::Windows::Graphics::Capture::IGraphicsCaptureItem),
            winrt::put_abi(item));
        if (FAILED(hr) || !item) {
            outcome.reason = "wgc_init_failed";
            outcome.message = win::FormatWinError(hr, "CreateForMonitor");
            cleanupThread();
            finishInit(false);
            return;
        }

        winrt::Windows::Graphics::SizeInt32 poolSize{srcWidth, srcHeight};
        framePool = winrt_capture::Direct3D11CaptureFramePool::CreateFreeThreaded(
            winrtDevice, winrt_dx::DirectXPixelFormat::B8G8R8A8UIntNormalized, 3, poolSize);
        if (!framePool) {
            outcome.reason = "wgc_init_failed";
            outcome.message = "CreateFreeThreaded returned null frame pool";
            cleanupThread();
            finishInit(false);
            return;
        }
        captureSession = framePool.CreateCaptureSession(item);
        if (!captureSession) {
            outcome.reason = "wgc_init_failed";
            outcome.message = "CreateCaptureSession returned null session";
            cleanupThread();
            finishInit(false);
            return;
        }
        try {
            captureSession.IsCursorCaptureEnabled(false);
        } catch (...) {
            // Cursor exclusion is best-effort on older builds.
        }

        frameToken = framePool.FrameArrived(
            [this](const winrt_capture::Direct3D11CaptureFramePool& sender,
                   const winrt::Windows::Foundation::IInspectable&) {
                OnFrameArrived(sender);
            });
        frameHandlerRegistered = true;

        captureSession.StartCapture();
        const uint64_t baseUs = win::QpcNowUs();
        baseQpcUs.store(baseUs, std::memory_order_release);
        streaming.store(true);
        finishInit(true);

        // Staging texture + NV12 buffer reused across frames.
        ComPtr<ID3D11Texture2D> staging;
        int stagingWidth = 0;
        int stagingHeight = 0;
        std::vector<uint8_t> nv12(static_cast<size_t>(outWidth) * static_cast<size_t>(outHeight) * 3 / 2);

        uint64_t nextFrameSeq = 1;
        uint64_t lastPtsUs = 0;
        bool firstFrame = true;
        uint64_t nextImagePtsUs = 1;

        // Strict minimum-spacing frame limiter (same semantics as
        // rtmedia.FrameLimiter): the first frame is emitted immediately, each
        // subsequent frame only when its arrival timestamp is at or after
        // nextAllowedArrivalUs, and nextAllowedArrivalUs is always anchored to
        // now + interval (never accumulating credit). Arrivals before the
        // deadline are closed and counted as skipped; nothing is queued.
        int appliedMaxFps = maxFps.load(std::memory_order_acquire);
        if (!IsValidMaxFps(appliedMaxFps)) appliedMaxFps = kMaxFpsDefault;
        int64_t limiterIntervalUs =
            (1000000LL + static_cast<int64_t>(appliedMaxFps) - 1) / appliedMaxFps;
        bool hasEmittedFrame = false;
        uint64_t lastEmitArrivalUs = 0;
        uint64_t nextAllowedArrivalUs = 0;

        // Rolling measured output fps (1s window) updated on enqueued samples.
        uint64_t fpsWindowStartUs = baseUs;
        uint64_t fpsWindowFrames = 0;

        while (!stop.load()) {
            winrt_capture::Direct3D11CaptureFrame frame{nullptr};
            uint64_t arrivalAbsUs = 0;
            {
                std::unique_lock<std::mutex> lock(frameMutex);
                frameCv.wait_for(lock, std::chrono::milliseconds(200), [&]() {
                    return stop.load() || latestFrame != nullptr;
                });
                if (stop.load()) break;
                if (latestFrame == nullptr) {
                    // Check device loss even when frames are not arriving.
                    const HRESULT removed = d3d.device->GetDeviceRemovedReason();
                    if (FAILED(removed)) {
                        NotifyInterrupted("device_lost",
                                          "D3D11 device removed: " + win::FormatWinError(removed));
                        break;
                    }
                    continue;
                }
                frame = latestFrame;
                latestFrame = nullptr;
                arrivalAbsUs = latestFrameArrivalUs;
            }
            if (stop.load()) {
                if (frame) {
                    try {
                        frame.Close();
                    } catch (...) {
                    }
                }
                break;
            }

            const HRESULT removed = d3d.device->GetDeviceRemovedReason();
            if (FAILED(removed)) {
                try {
                    frame.Close();
                } catch (...) {
                }
                NotifyInterrupted("device_lost", "D3D11 device removed: " + win::FormatWinError(removed));
                break;
            }

            // Apply live maxFps changes without accumulating catch-up credit.
            const int currentMaxFps = maxFps.load(std::memory_order_acquire);
            if (currentMaxFps != appliedMaxFps && IsValidMaxFps(currentMaxFps)) {
                appliedMaxFps = currentMaxFps;
                limiterIntervalUs =
                    (1000000LL + static_cast<int64_t>(appliedMaxFps) - 1) / appliedMaxFps;
                if (hasEmittedFrame) nextAllowedArrivalUs = lastEmitArrivalUs + limiterIntervalUs;
            }
            // Clamp out-of-order/backward arrival timestamps to the last
            // observed arrival so clock rollback cannot create a burst.
            const uint64_t gateArrivalUs =
                arrivalAbsUs > lastEmitArrivalUs ? arrivalAbsUs : lastEmitArrivalUs;
            if (hasEmittedFrame && gateArrivalUs < nextAllowedArrivalUs) {
                skippedFpsFrames.fetch_add(1, std::memory_order_relaxed);
                try {
                    frame.Close();
                } catch (...) {
                }
                continue;
            }
            lastEmitArrivalUs = gateArrivalUs;
            nextAllowedArrivalUs = lastEmitArrivalUs + static_cast<uint64_t>(limiterIntervalUs);
            hasEmittedFrame = true;

            const uint64_t captureStartUs = arrivalAbsUs > baseUs ? arrivalAbsUs - baseUs : 0;

            try {
                auto texture = TextureFromSurface(frame.Surface());
                D3D11_TEXTURE2D_DESC srcDesc{};
                texture->GetDesc(&srcDesc);
                if (srcDesc.Width == 0 || srcDesc.Height == 0) {
                    frame.Close();
                    continue;
                }
                if (!staging || stagingWidth != static_cast<int>(srcDesc.Width) ||
                    stagingHeight != static_cast<int>(srcDesc.Height)) {
                    staging.Reset();
                    D3D11_TEXTURE2D_DESC desc{};
                    desc.Width = srcDesc.Width;
                    desc.Height = srcDesc.Height;
                    desc.MipLevels = 1;
                    desc.ArraySize = 1;
                    desc.Format = DXGI_FORMAT_B8G8R8A8_UNORM;
                    desc.SampleDesc.Count = 1;
                    desc.Usage = D3D11_USAGE_STAGING;
                    desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
                    hr = d3d.device->CreateTexture2D(&desc, nullptr, staging.GetAddressOf());
                    if (FAILED(hr) || !staging) {
                        frame.Close();
                        NotifyInterrupted("capture_failed",
                                          "failed to create staging texture: " + win::FormatWinError(hr));
                        break;
                    }
                    stagingWidth = static_cast<int>(srcDesc.Width);
                    stagingHeight = static_cast<int>(srcDesc.Height);
                }
                d3d.context->CopyResource(staging.Get(), texture.get());
                D3D11_MAPPED_SUBRESOURCE mapped{};
                hr = d3d.context->Map(staging.Get(), 0, D3D11_MAP_READ, 0, &mapped);
                if (FAILED(hr) || mapped.pData == nullptr) {
                    frame.Close();
                    NotifyInterrupted("capture_failed",
                                      "staging Map failed: " + win::FormatWinError(hr));
                    break;
                }
                BgraToNv12(static_cast<const uint8_t*>(mapped.pData), static_cast<int>(mapped.RowPitch),
                           stagingWidth, stagingHeight, nv12.data(), outWidth, outHeight);
                if (imageTap) {
                    // Copy the current BGRA staging frame into the image tap's
                    // single latest-frame slot. The worker encodes off-thread;
                    // this path never waits for JPEG/WIC or grows a queue.
                    uint64_t imagePts = arrivalAbsUs > baseUs ? arrivalAbsUs - baseUs : 0;
                    if (imagePts < nextImagePtsUs) imagePts = nextImagePtsUs;
                    nextImagePtsUs = imagePts + 1;
                    imageTap->Submit(static_cast<const uint8_t*>(mapped.pData),
                                     static_cast<int>(mapped.RowPitch), imagePts, imagePts);
                }
                d3d.context->Unmap(staging.Get(), 0);
                frame.Close();
            } catch (const winrt::hresult_error& e) {
                try {
                    frame.Close();
                } catch (...) {
                }
                NotifyInterrupted("capture_failed", "WGC frame processing failed: " +
                                                        win::FormatWinError(e.code(), "hresult"));
                break;
            } catch (...) {
                try {
                    frame.Close();
                } catch (...) {
                }
                NotifyInterrupted("capture_failed", "WGC frame processing failed");
                break;
            }

            const int pendingKbps = pendingBitrateKbps.exchange(0);
            if (pendingKbps > 0) {
                if (encoder.SetBitrateKbps(pendingKbps)) {
                    bitrateKbps = pendingKbps;
                    bitrateKbpsAtomic.store(pendingKbps, std::memory_order_release);
                }
            }

            const uint64_t nowUs = win::QpcNowUs();
            uint64_t ptsUs = nowUs > baseUs ? nowUs - baseUs : 0;
            if (ptsUs <= lastPtsUs) ptsUs = lastPtsUs + 1;
            lastPtsUs = ptsUs;

            const bool forceKey = firstFrame || requestKeyframe.exchange(false);
            firstFrame = false;
            const int reqFps = requestedFps.load(std::memory_order_acquire);
            const int effFps = std::max(
                kMaxFpsMin, std::min(reqFps > 0 ? reqFps : fps, appliedMaxFps));
            const int64_t duration100ns = 10000000LL / effFps;

            bool produced = false;
            bool isKey = false;
            std::string encodeErr;
            std::vector<uint8_t> annexB;
            if (!encoder.Encode(nv12.data(), nv12.size(), ptsUs, duration100ns, forceKey, produced,
                                annexB, isKey, encodeErr)) {
                NotifyInterrupted("encode_failed", "H.264 encode failed: " + encodeErr);
                break;
            }
            if (!produced || annexB.empty()) continue;

            const uint64_t encodeDoneUs = std::max(ptsUs, win::QpcNowUs() > baseUs
                                                              ? win::QpcNowUs() - baseUs
                                                              : 0);
            EncodedSample sample;
            sample.frameSeq = nextFrameSeq;
            sample.ptsUs = ptsUs;
            sample.captureStartUs = std::min(captureStartUs, ptsUs);
            sample.encodeDoneUs = encodeDoneUs;
            sample.width = static_cast<uint32_t>(outWidth);
            sample.height = static_cast<uint32_t>(outHeight);
            sample.keyframe = isKey;
            sample.annexB = std::move(annexB);

            const PushResult pr = queue.Push(std::move(sample));
            if (pr == PushResult::Enqueued) {
                ++nextFrameSeq;
                ++fpsWindowFrames;
                const uint64_t fpsNowUs = win::QpcNowUs();
                const uint64_t elapsedUs =
                    fpsNowUs > fpsWindowStartUs ? fpsNowUs - fpsWindowStartUs : 0;
                if (elapsedUs >= 1000000ULL) {
                    const int rounded =
                        static_cast<int>((fpsWindowFrames * 1000000ULL + elapsedUs / 2) / elapsedUs);
                    measuredFps.store(rounded, std::memory_order_release);
                    fpsWindowFrames = 0;
                    fpsWindowStartUs = fpsNowUs;
                }
            } else if (pr == PushResult::DroppedNonKey) {
                // Backpressure: dropped a P frame, request IDR for recovery.
                requestKeyframe.store(true);
            }
        }
    } catch (const winrt::hresult_error& e) {
        if (!outcome.ok) {
            outcome.reason = "wgc_init_failed";
            outcome.message = win::FormatWinError(e.code(), "WinRT capture error");
            finishInit(false);
        } else {
            NotifyInterrupted("capture_failed", win::FormatWinError(e.code(), "WinRT capture error"));
        }
    } catch (...) {
        if (!outcome.ok) {
            outcome.reason = "wgc_init_failed";
            outcome.message = "unknown WinRT capture error";
            finishInit(false);
        } else {
            NotifyInterrupted("capture_failed", "unknown WinRT capture error");
        }
    }

    // Teardown on the capture thread.
    if (frameHandlerRegistered && framePool) {
        try {
            framePool.FrameArrived(frameToken);
        } catch (...) {
        }
    }
    if (captureSession) {
        try {
            captureSession.Close();
        } catch (...) {
        }
        captureSession = nullptr;
    }
    if (framePool) {
        try {
            framePool.Close();
        } catch (...) {
        }
        framePool = nullptr;
    }
    item = nullptr;
    cleanupThread();
}

MediaSession::MediaSession(SessionCallbacks callbacks)
    : impl_(std::make_unique<Impl>(std::move(callbacks))) {}

MediaSession::~MediaSession() { Stop(); }

bool MediaSession::Start(const StartOptions& options, StartResult& result, std::string& errReason,
                         std::string& errMessage) {
    errReason.clear();
    errMessage.clear();
    Impl& d = *impl_;

    if (!IsValidScalePercent(options.scalePercent)) {
        errReason = "invalid_scale_percent";
        errMessage = "scalePercent must be an integer 10..100 on the 5-percent step grid";
        return false;
    }
    if (!IsValidMaxFps(options.maxFps) || options.fps < kMaxFpsMin || options.fps > kMaxFpsMax) {
        errReason = "invalid_options";
        errMessage = "fps/maxFps must be integers 1..30";
        return false;
    }
    if (options.bitrateKbps <= 0 || options.maxLongEdge <= 0) {
        errReason = "invalid_options";
        errMessage = "bitrateKbps and maxLongEdge must be positive";
        return false;
    }
    if (options.imageTap) {
        if (options.bufferMinFps < kBufferMinFpsMin || options.bufferMinFps > kBufferMinFpsMax) {
            errReason = "invalid_options";
            errMessage = "bufferMinFps must be an integer 1..30";
            return false;
        }
        if (options.bufferMinFps > options.maxFps) {
            errReason = "invalid_options";
            errMessage = "bufferMinFps must not exceed maxFps";
            return false;
        }
        if (options.imageTapQuality < kImageTapMinQuality ||
            options.imageTapQuality > kImageTapMaxQuality) {
            errReason = "invalid_options";
            errMessage = "imageTapQuality must be an integer 1..100";
            return false;
        }
        if (options.imageTapMaxBytes < static_cast<int>(kImageTapMinMaxBytes) ||
            static_cast<size_t>(options.imageTapMaxBytes) > kImageTapMaxMaxBytes) {
            errReason = "invalid_options";
            errMessage = "imageTapMaxBytes is outside the supported range";
            return false;
        }
    }

    const int effectiveFps = std::min(options.fps, options.maxFps);
    d.fps = effectiveFps;
    d.bitrateKbps = options.bitrateKbps;
    d.maxLongEdge = options.maxLongEdge;
    d.requestedFps.store(options.fps, std::memory_order_release);
    d.maxFps.store(options.maxFps, std::memory_order_release);
    d.requestedMaxFps.store(options.maxFps, std::memory_order_release);
    d.scalePercent.store(options.scalePercent, std::memory_order_release);
    d.requestedScalePercent.store(options.scalePercent, std::memory_order_release);
    d.bitrateKbpsAtomic.store(options.bitrateKbps, std::memory_order_release);
    d.requestedBitrateKbps.store(options.bitrateKbps, std::memory_order_release);
    d.measuredFps.store(0, std::memory_order_release);
    d.skippedFpsFrames.store(0, std::memory_order_release);
    d.imageTapEnabled.store(options.imageTap, std::memory_order_release);
    d.bufferMinFps.store(options.bufferMinFps, std::memory_order_release);
    d.imageTapQuality.store(options.imageTapQuality, std::memory_order_release);
    d.imageTapMaxBytes.store(options.imageTapMaxBytes, std::memory_order_release);

    d.stop.store(false);
    d.streaming.store(false);
    d.interruptNotified.store(false);
    d.requestKeyframe.store(true);
    d.pendingBitrateKbps.store(0);

    // Fresh queue for this capture session.
    d.queue.Reset();

    d.writerStarted.store(true);
    d.writerThread = std::thread([&d]() { d.WriterMain(); });
    d.captureStarted.store(true);
    std::promise<InitOutcome> promise;
    auto future = promise.get_future();
    d.captureThread = std::thread([&d, p = std::move(promise)]() mutable {
        d.CaptureMain(std::move(p));
    });

    InitOutcome outcome = future.get();
    if (!outcome.ok) {
        d.stop.store(true);
        d.queue.Close();
        d.stopCv.notify_all();
        if (d.captureThread.joinable()) d.captureThread.join();
        if (d.writerThread.joinable()) d.writerThread.join();
        d.captureStarted.store(false);
        d.writerStarted.store(false);
        errReason = outcome.reason.empty() ? "capture_init_failed" : outcome.reason;
        errMessage = outcome.message.empty() ? "capture initialization failed" : outcome.message;
        return false;
    }

    d.monitorThread = std::thread([&d]() { d.MonitorMain(); });

    result.encoder = outcome.encoder;
    result.width = d.outWidth;
    result.height = d.outHeight;
    result.sourceWidth = d.sourceWidth;
    result.sourceHeight = d.sourceHeight;
    result.fps = std::min(options.fps, options.maxFps);
    result.bitrateKbps = d.bitrateKbps;
    result.scalePercent = options.scalePercent;
    result.maxFps = options.maxFps;
    result.requestedFps = options.fps;
    result.requestedMaxFps = options.maxFps;
    result.requestedScalePercent = options.scalePercent;
    result.requestedBitrateKbps = options.bitrateKbps;
    result.imageTap = options.imageTap;
    result.bufferMinFps = options.bufferMinFps;
    result.imageTapQuality = options.imageTapQuality;
    result.imageTapMaxBytes = options.imageTapMaxBytes;
    result.baseQpcUs = d.baseQpcUs.load(std::memory_order_acquire);
    return true;
}

void MediaSession::Stop() {
    Impl& d = *impl_;
    d.stop.store(true);
    d.streaming.store(false);
    d.queue.Close();
    d.frameCv.notify_all();
    d.stopCv.notify_all();
    if (d.monitorThread.joinable()) d.monitorThread.join();
    if (d.captureThread.joinable()) d.captureThread.join();
    if (d.writerThread.joinable()) d.writerThread.join();
    d.captureStarted.store(false);
    d.writerStarted.store(false);
}

bool MediaSession::IsStreaming() const {
    return impl_ && impl_->streaming.load() && !impl_->stop.load();
}

SessionStatus MediaSession::Feedback(int targetBitrateKbps, int fps, bool requestKeyframe) {
    if (!impl_) return {};
    Impl& d = *impl_;
    if (targetBitrateKbps > 0) {
        d.requestedBitrateKbps.store(targetBitrateKbps, std::memory_order_release);
        d.pendingBitrateKbps.store(targetBitrateKbps, std::memory_order_release);
    }
    if (fps > 0 && IsValidMaxFps(fps)) {
        const int previous = d.requestedMaxFps.exchange(fps, std::memory_order_acq_rel);
        d.maxFps.store(fps, std::memory_order_release);
        if (previous != fps) d.requestKeyframe.store(true, std::memory_order_release);
        std::lock_guard<std::mutex> lock(d.imageTapMutex);
        if (d.imageTapPtr != nullptr) {
            d.imageTapPtr->SetRate(fps, d.bufferMinFps.load(std::memory_order_acquire));
        }
    }
    if (requestKeyframe) d.requestKeyframe.store(true, std::memory_order_release);
    return Status();
}

bool MediaSession::Configure(const ConfigureOptions& options, ConfigureResult& result,
                             std::string& errReason, std::string& errMessage) {
    errReason.clear();
    errMessage.clear();
    result = ConfigureResult{};
    if (!impl_) {
        errReason = "no_active_session";
        errMessage = "capture session is not initialized";
        return false;
    }
    Impl& d = *impl_;
    if (!d.streaming.load(std::memory_order_acquire)) {
        errReason = "capture_not_streaming";
        errMessage = "capture is not streaming";
        result.status = Status();
        return false;
    }
    if (options.hasScalePercent && !IsValidScalePercent(options.scalePercent)) {
        errReason = "invalid_scale_percent";
        errMessage = "scalePercent must be an integer 10..100 on the 5-percent step grid";
        return false;
    }
    if (options.hasMaxFps && !IsValidMaxFps(options.maxFps)) {
        errReason = "invalid_max_fps";
        errMessage = "maxFps must be an integer 1..30";
        return false;
    }
    if (options.hasBitrateKbps && (options.bitrateKbps <= 0)) {
        errReason = "invalid_bitrate";
        errMessage = "bitrateKbps must be positive";
        return false;
    }
    if (options.hasBufferMinFps &&
        (options.bufferMinFps < kBufferMinFpsMin || options.bufferMinFps > kBufferMinFpsMax)) {
        errReason = "invalid_buffer_min_fps";
        errMessage = "bufferMinFps must be an integer 1..30";
        return false;
    }
    const int effectiveMaxFps = options.hasMaxFps ? options.maxFps
                                                  : d.requestedMaxFps.load(std::memory_order_acquire);
    const int effectiveBufferMinFps = options.hasBufferMinFps
                                          ? options.bufferMinFps
                                          : d.bufferMinFps.load(std::memory_order_acquire);
    if (effectiveBufferMinFps > effectiveMaxFps) {
        errReason = "invalid_buffer_min_fps";
        errMessage = "bufferMinFps must not exceed maxFps";
        return false;
    }

    const int currentScale = d.scalePercent.load(std::memory_order_acquire);
    if (options.hasScalePercent && options.scalePercent != currentScale) {
        // Geometry changes require re-creating the encoder/output textures, so
        // we refuse to mutate partial state and ask the caller to restart
        // capture with new StartOptions. No frames are dropped or queued.
        result.applied = false;
        result.requiresRestart = true;
        result.pendingScalePercent = options.scalePercent;
        result.status = Status();
        // Report what was requested while actual stays at the live geometry.
        result.status.requestedScalePercent = options.scalePercent;
        if (options.hasMaxFps) {
            result.pendingMaxFps = options.maxFps;
            result.status.requestedMaxFps = options.maxFps;
        }
        if (options.hasBitrateKbps) {
            result.pendingBitrateKbps = options.bitrateKbps;
            result.status.requestedBitrateKbps = options.bitrateKbps;
        }
        return true;
    }

    if (options.hasMaxFps) {
        const int previous = d.requestedMaxFps.exchange(options.maxFps, std::memory_order_acq_rel);
        d.maxFps.store(options.maxFps, std::memory_order_release);
        if (previous != options.maxFps) {
            d.requestKeyframe.store(true, std::memory_order_release);
        }
        result.maxFpsApplied = true;
    }
    if (options.hasBitrateKbps) {
        d.requestedBitrateKbps.store(options.bitrateKbps, std::memory_order_release);
        d.pendingBitrateKbps.store(options.bitrateKbps, std::memory_order_release);
        result.bitrateKbpsApplied = true;
    }
    if (options.hasBufferMinFps) {
        d.bufferMinFps.store(options.bufferMinFps, std::memory_order_release);
    }
    if (options.hasMaxFps || options.hasBufferMinFps) {
        const int liveMaxFps = d.requestedMaxFps.load(std::memory_order_acquire);
        const int liveBufferMinFps = d.bufferMinFps.load(std::memory_order_acquire);
        std::lock_guard<std::mutex> lock(d.imageTapMutex);
        if (d.imageTapPtr != nullptr) {
            d.imageTapPtr->SetRate(liveMaxFps, liveBufferMinFps);
        }
    }
    if (options.requestKeyframe) d.requestKeyframe.store(true, std::memory_order_release);

    result.applied = true;
    result.requiresRestart = false;
    result.status = Status();
    return true;
}

SessionStatus MediaSession::Status() const {
    SessionStatus st;
    if (!impl_) return st;
    const Impl& d = *impl_;
    st.streaming = d.streaming.load(std::memory_order_acquire) && !d.stop.load(std::memory_order_acquire);
    st.width = d.outWidth;
    st.height = d.outHeight;
    st.sourceWidth = d.sourceWidth;
    st.sourceHeight = d.sourceHeight;
    st.scalePercent = d.scalePercent.load(std::memory_order_acquire);
    st.maxFps = d.maxFps.load(std::memory_order_acquire);
    st.requestedFps = d.requestedFps.load(std::memory_order_acquire);
    st.requestedMaxFps = d.requestedMaxFps.load(std::memory_order_acquire);
    st.requestedScalePercent = d.requestedScalePercent.load(std::memory_order_acquire);
    st.requestedBitrateKbps = d.requestedBitrateKbps.load(std::memory_order_acquire);
    const int reqFps = st.requestedFps > 0 ? st.requestedFps : st.maxFps;
    st.fps = std::max(kMaxFpsMin, std::min(reqFps, st.maxFps));
    st.bitrateKbps = d.bitrateKbpsAtomic.load(std::memory_order_acquire);
    st.measuredFps = d.measuredFps.load(std::memory_order_acquire);
    st.skippedFrames = d.skippedFpsFrames.load(std::memory_order_acquire);
    st.droppedFrames = d.queue.DroppedTotal();
    st.imageTap = d.imageTapEnabled.load(std::memory_order_acquire);
    st.bufferMinFps = d.bufferMinFps.load(std::memory_order_acquire);
    {
        std::lock_guard<std::mutex> lock(d.imageTapMutex);
        if (d.imageTapPtr != nullptr) {
            st.imageTapDropped = d.imageTapPtr->DroppedTotal();
            st.imageTapEncoded = d.imageTapPtr->EncodedTotal();
        }
    }
    return st;
}

}  // namespace ocu::media
