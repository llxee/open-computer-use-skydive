#include "media/image_tap.h"

#include <windows.h>
#include <objbase.h>
#include <wincodec.h>
#include <wrl/client.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstring>
#include <mutex>
#include <thread>

namespace ocu::media {

using Microsoft::WRL::ComPtr;

namespace {

struct PendingFrame {
    uint64_t ptsUs = 0;
    uint64_t capturedAtUs = 0;
};

bool ValidDimension(int v) { return v >= 2 && v <= 16384; }

bool EncodeJpegWithWic(IWICImagingFactory* factory, const uint8_t* bgra, int srcW, int srcH,
                       int dstW, int dstH, int quality, size_t maxBytes,
                       std::vector<uint8_t>& out) {
    out.clear();
    if (factory == nullptr || bgra == nullptr || !ValidDimension(srcW) || !ValidDimension(srcH) ||
        !ValidDimension(dstW) || !ValidDimension(dstH)) {
        return false;
    }
    const uint64_t rowBytes = static_cast<uint64_t>(srcW) * 4u;
    const uint64_t totalBytes = rowBytes * static_cast<uint64_t>(srcH);
    if (rowBytes > 0xFFFFFFFFu || totalBytes > 0xFFFFFFFFu) return false;
    if (totalBytes > 256u * 1024u * 1024u) return false;

    ComPtr<IWICBitmap> bitmap;
    HRESULT hr = factory->CreateBitmapFromMemory(
        static_cast<UINT>(srcW), static_cast<UINT>(srcH), GUID_WICPixelFormat32bppBGRA,
        static_cast<UINT>(rowBytes), static_cast<UINT>(totalBytes),
        const_cast<BYTE*>(bgra), bitmap.GetAddressOf());
    if (FAILED(hr) || !bitmap) return false;

    ComPtr<IWICBitmapScaler> scaler;
    hr = factory->CreateBitmapScaler(scaler.GetAddressOf());
    if (FAILED(hr) || !scaler) return false;
    hr = scaler->Initialize(bitmap.Get(), static_cast<UINT>(dstW), static_cast<UINT>(dstH),
                            WICBitmapInterpolationModeFant);
    if (FAILED(hr)) return false;

    ComPtr<IWICFormatConverter> converter;
    hr = factory->CreateFormatConverter(converter.GetAddressOf());
    if (FAILED(hr) || !converter) return false;
    hr = converter->Initialize(scaler.Get(), GUID_WICPixelFormat24bppBGR,
                               WICBitmapDitherTypeNone, nullptr, 0.0,
                               WICBitmapPaletteTypeCustom);
    if (FAILED(hr)) return false;

    ComPtr<IStream> memStream;
    hr = CreateStreamOnHGlobal(nullptr, TRUE, memStream.GetAddressOf());
    if (FAILED(hr) || !memStream) return false;

    ComPtr<IWICStream> wicStream;
    hr = factory->CreateStream(wicStream.GetAddressOf());
    if (FAILED(hr) || !wicStream) return false;
    hr = wicStream->InitializeFromIStream(memStream.Get());
    if (FAILED(hr)) return false;

    ComPtr<IWICBitmapEncoder> encoder;
    hr = factory->CreateEncoder(GUID_ContainerFormatJpeg, nullptr, encoder.GetAddressOf());
    if (FAILED(hr) || !encoder) return false;
    hr = encoder->Initialize(wicStream.Get(), WICBitmapEncoderNoCache);
    if (FAILED(hr)) return false;

    ComPtr<IWICBitmapFrameEncode> frame;
    ComPtr<IPropertyBag2> props;
    hr = encoder->CreateNewFrame(frame.GetAddressOf(), props.GetAddressOf());
    if (FAILED(hr) || !frame) return false;
    if (props) {
        PROPBAG2 option{};
        option.pstrName = const_cast<LPOLESTR>(L"ImageQuality");
        VARIANT value;
        VariantInit(&value);
        value.vt = VT_R4;
        value.fltVal = static_cast<float>(std::clamp(quality, 1, 100)) / 100.0f;
        (void)props->Write(1, &option, &value);
        VariantClear(&value);
    }
    hr = frame->Initialize(props.Get());
    if (FAILED(hr)) return false;
    hr = frame->SetSize(static_cast<UINT>(dstW), static_cast<UINT>(dstH));
    if (FAILED(hr)) return false;
    WICPixelFormatGUID pixelFormat = GUID_WICPixelFormat24bppBGR;
    hr = frame->SetPixelFormat(&pixelFormat);
    if (FAILED(hr)) return false;
    hr = frame->WriteSource(converter.Get(), nullptr);
    if (FAILED(hr)) return false;
    hr = frame->Commit();
    if (FAILED(hr)) return false;
    hr = encoder->Commit();
    if (FAILED(hr)) return false;

    STATSTG stat{};
    hr = memStream->Stat(&stat, STATFLAG_NONAME);
    if (FAILED(hr)) return false;
    const uint64_t size = static_cast<uint64_t>(stat.cbSize.QuadPart);
    if (size == 0 || size > maxBytes || size > kImageTapMaxMaxBytes) return false;

    LARGE_INTEGER zero{};
    if (FAILED(memStream->Seek(zero, STREAM_SEEK_SET, nullptr))) return false;
    out.resize(static_cast<size_t>(size));
    ULONG read = 0;
    hr = memStream->Read(out.data(), static_cast<ULONG>(out.size()), &read);
    if (FAILED(hr) || read != out.size()) {
        out.clear();
        return false;
    }
    return true;
}

}  // namespace

struct ImageTap::Impl {
    ImageTapOptions options;
    ImageTapSink sink;

    std::mutex mu;
    std::condition_variable cv;
    bool started = false;
    bool stopped = false;
    bool ready = false;
    bool initOk = false;
    std::string initError;

    bool hasPending = false;
    PendingFrame pendingMeta;
    std::vector<uint8_t> pendingBuf;

    std::thread worker;

    std::atomic<uint64_t> frameId{0};
    std::atomic<uint64_t> dropped{0};
    std::atomic<uint64_t> encoded{0};
    std::atomic<uint64_t> encodeFailures{0};
    std::atomic<uint64_t> overwritten{0};

    std::atomic<int> maxFps{30};
    std::atomic<int> bufferMinFps{kBufferMinFpsDefault};

    // Capture-thread-only limiter state.
    int appliedImageFps = kBufferMinFpsDefault;
    uint64_t intervalUs = 200000;
    bool hasEmitted = false;
    uint64_t lastEmitUs = 0;
    uint64_t nextAllowedUs = 0;

    void WorkerMain() {
        initOk = false;
        HRESULT coHr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
        const bool coInit = SUCCEEDED(coHr);
        ComPtr<IWICImagingFactory> factory;
        if (!coInit) {
            initError = "com_init_failed";
        } else {
            HRESULT hr = CoCreateInstance(CLSID_WICImagingFactory, nullptr, CLSCTX_INPROC_SERVER,
                                          IID_PPV_ARGS(factory.GetAddressOf()));
            if (FAILED(hr) || !factory) initError = "wic_factory_unavailable";
        }
        {
            std::lock_guard<std::mutex> lock(mu);
            ready = true;
            initOk = initError.empty() && factory != nullptr;
            if (!initOk && initError.empty()) initError = "wic_factory_unavailable";
        }
        cv.notify_all();
        if (!initOk) {
            factory.Reset();
            if (coInit) CoUninitialize();
            return;
        }

        std::vector<uint8_t> local;
        const size_t rowBytes = static_cast<size_t>(options.sourceWidth) * 4u;
        local.resize(rowBytes * static_cast<size_t>(options.sourceHeight));

        int lastQuality = 0;
        for (;;) {
            PendingFrame meta;
            {
                std::unique_lock<std::mutex> lock(mu);
                cv.wait(lock, [&]() { return stopped || hasPending; });
                if (stopped) break;
                if (!hasPending) continue;
                local.swap(pendingBuf);
                meta = pendingMeta;
                hasPending = false;
            }

            const int requestedQuality =
                std::clamp(options.quality, kImageTapMinQuality, kImageTapMaxQuality);
            int qualities[3] = {
                requestedQuality,
                std::max(kImageTapMinQuality, requestedQuality * 3 / 4),
                std::max(kImageTapMinQuality, requestedQuality / 2),
            };
            std::vector<uint8_t> jpeg;
            bool ok = false;
            for (int qi = 0; qi < 3 && !ok; ++qi) {
                int q = qualities[qi];
                if (qi > 0 && q == lastQuality) continue;
                lastQuality = q;
                ok = EncodeJpegWithWic(factory.Get(), local.data(), options.sourceWidth,
                                       options.sourceHeight, options.imageWidth, options.imageHeight,
                                       q, options.maxImageBytes, jpeg);
                if (ok) {
                    lastQuality = q;
                    break;
                }
            }
            if (!ok) {
                encodeFailures.fetch_add(1);
                dropped.fetch_add(1);
                continue;
            }

            frameId.fetch_add(1);
            encoded.fetch_add(1);
            ipc::ImageHeader header;
            header.frameId = frameId.load();
            header.ptsUs = meta.ptsUs;
            header.capturedAtUs = meta.capturedAtUs;
            header.geometryRevision = options.geometryRevision;
            header.sourceWidth = static_cast<uint32_t>(options.sourceWidth);
            header.sourceHeight = static_cast<uint32_t>(options.sourceHeight);
            header.imageWidth = static_cast<uint32_t>(options.imageWidth);
            header.imageHeight = static_cast<uint32_t>(options.imageHeight);
            header.monitorLeft = options.monitorLeft;
            header.monitorTop = options.monitorTop;
            header.monitorRight = options.monitorRight;
            header.monitorBottom = options.monitorBottom;
            header.dpi = options.dpi;
            header.scalePercent = static_cast<uint16_t>(options.scalePercent);
            header.format = ipc::kImageFormatJPEG;
            header.quality = static_cast<uint8_t>(lastQuality);
            const uint64_t droppedCount = dropped.load();
            header.droppedImages = droppedCount > 0xFFFFFFFFull
                                       ? 0xFFFFFFFFu
                                       : static_cast<uint32_t>(droppedCount);
            header.payloadBytes = static_cast<uint32_t>(jpeg.size());
            if (sink && !sink(header, jpeg)) {
                std::lock_guard<std::mutex> lock(mu);
                stopped = true;
                break;
            }
        }
        // Release all WIC stream/encoder COM references while COM is still
        // initialized, before CoUninitialize on this worker thread.
        factory.Reset();
        if (coInit) CoUninitialize();
    }
};

ImageTap::ImageTap(ImageTapOptions options, ImageTapSink sink)
    : impl_(std::make_unique<Impl>()) {
    impl_->options = options;
    impl_->sink = std::move(sink);
    const int maxFps = std::clamp(options.maxFps, 1, 30);
    const int bufFps = std::clamp(options.bufferMinFps, kBufferMinFpsMin, kBufferMinFpsMax);
    impl_->maxFps.store(maxFps);
    impl_->bufferMinFps.store(bufFps);
    const int effFps = std::max(1, std::min(maxFps, bufFps));
    impl_->appliedImageFps = effFps;
    impl_->intervalUs = (1000000ull + static_cast<uint64_t>(effFps) - 1u) /
                        static_cast<uint64_t>(effFps);
}

ImageTap::~ImageTap() { Stop(); }

bool ImageTap::Start(std::string& errReason, std::string& errMessage) {
    errReason.clear();
    errMessage.clear();
    Impl& d = *impl_;
    if (d.started) return true;
    if (!ValidDimension(d.options.sourceWidth) || !ValidDimension(d.options.sourceHeight) ||
        !ValidDimension(d.options.imageWidth) || !ValidDimension(d.options.imageHeight)) {
        errReason = "invalid_image_tap_options";
        errMessage = "image tap dimensions must be in range 2..16384";
        return false;
    }
    if (d.options.scalePercent < 10 || d.options.scalePercent > 100 ||
        (d.options.scalePercent - 10) % 5 != 0) {
        errReason = "invalid_image_tap_options";
        errMessage = "image tap scalePercent must be 10..100 on the 5-percent step grid";
        return false;
    }
    if (d.options.quality < kImageTapMinQuality || d.options.quality > kImageTapMaxQuality) {
        errReason = "invalid_image_tap_options";
        errMessage = "image tap quality must be 1..100";
        return false;
    }
    if (d.options.maxImageBytes < kImageTapMinMaxBytes ||
        d.options.maxImageBytes > kImageTapMaxMaxBytes) {
        errReason = "invalid_image_tap_options";
        errMessage = "image tap maxImageBytes is outside the supported range";
        return false;
    }
    const uint64_t rowBytes = static_cast<uint64_t>(d.options.sourceWidth) * 4u;
    const uint64_t totalBytes = rowBytes * static_cast<uint64_t>(d.options.sourceHeight);
    if (totalBytes == 0 || totalBytes > 256u * 1024u * 1024u) {
        errReason = "invalid_image_tap_options";
        errMessage = "image tap source frame is too large";
        return false;
    }
    {
        std::lock_guard<std::mutex> lock(d.mu);
        d.stopped = false;
        d.ready = false;
        d.initOk = false;
        d.initError.clear();
        d.hasPending = false;
        d.pendingBuf.resize(static_cast<size_t>(totalBytes));
    }
    d.started = true;
    d.worker = std::thread([&d]() { d.WorkerMain(); });
    {
        std::unique_lock<std::mutex> lock(d.mu);
        d.cv.wait(lock, [&]() { return d.ready; });
        if (!d.initOk) {
            errReason = d.initError.empty() ? "image_tap_unavailable" : d.initError;
            errMessage = "image tap WIC JPEG encoder is unavailable";
            d.stopped = true;
        }
    }
    if (!errReason.empty()) {
        d.cv.notify_all();
        if (d.worker.joinable()) d.worker.join();
        d.started = false;
        return false;
    }
    return true;
}

void ImageTap::Submit(const uint8_t* bgra, int stride, uint64_t ptsUs, uint64_t capturedAtUs) {
    Impl& d = *impl_;
    if (!d.started || bgra == nullptr) return;

    const int maxFps = std::clamp(d.maxFps.load(std::memory_order_acquire), 1, 30);
    const int bufFps = std::clamp(d.bufferMinFps.load(std::memory_order_acquire),
                                  kBufferMinFpsMin, kBufferMinFpsMax);
    const int effFps = std::max(1, std::min(maxFps, bufFps));
    if (effFps != d.appliedImageFps) {
        d.appliedImageFps = effFps;
        d.intervalUs = (1000000ull + static_cast<uint64_t>(effFps) - 1u) /
                       static_cast<uint64_t>(effFps);
        if (d.hasEmitted) d.nextAllowedUs = d.lastEmitUs + d.intervalUs;
    }
    uint64_t ts = ptsUs;
    if (d.hasEmitted && ts < d.lastEmitUs) ts = d.lastEmitUs;
    if (d.hasEmitted && ts < d.nextAllowedUs) {
        d.dropped.fetch_add(1);
        return;
    }
    d.lastEmitUs = ts;
    d.nextAllowedUs = ts <= UINT64_MAX - d.intervalUs ? ts + d.intervalUs : UINT64_MAX;
    d.hasEmitted = true;

    const size_t rowBytes = static_cast<size_t>(d.options.sourceWidth) * 4u;
    if (stride < 0 || static_cast<size_t>(stride) < rowBytes) {
        d.dropped.fetch_add(1);
        return;
    }
    {
        std::lock_guard<std::mutex> lock(d.mu);
        if (d.stopped) return;
        if (d.hasPending) {
            d.overwritten.fetch_add(1);
            d.dropped.fetch_add(1);
        }
        uint8_t* dst = d.pendingBuf.data();
        const uint8_t* src = bgra;
        for (int y = 0; y < d.options.sourceHeight; ++y) {
            std::memcpy(dst + static_cast<size_t>(y) * rowBytes, src, rowBytes);
            src += stride;
        }
        d.pendingMeta.ptsUs = ptsUs;
        d.pendingMeta.capturedAtUs = capturedAtUs;
        d.hasPending = true;
    }
    d.cv.notify_one();
}

void ImageTap::SetRate(int maxFps, int bufferMinFps) {
    Impl& d = *impl_;
    if (maxFps < 1 || maxFps > 30) maxFps = 30;
    if (bufferMinFps < kBufferMinFpsMin || bufferMinFps > kBufferMinFpsMax) {
        bufferMinFps = kBufferMinFpsDefault;
    }
    d.maxFps.store(maxFps, std::memory_order_release);
    d.bufferMinFps.store(bufferMinFps, std::memory_order_release);
}

void ImageTap::Stop() {
    Impl& d = *impl_;
    if (!d.started) return;
    {
        std::lock_guard<std::mutex> lock(d.mu);
        d.stopped = true;
        d.hasPending = false;
    }
    d.cv.notify_all();
    if (d.worker.joinable()) d.worker.join();
    d.started = false;
}

uint64_t ImageTap::DroppedTotal() const { return impl_->dropped.load(); }
uint64_t ImageTap::EncodedTotal() const { return impl_->encoded.load(); }
uint64_t ImageTap::EncodeFailures() const { return impl_->encodeFailures.load(); }
uint64_t ImageTap::OverwrittenTotal() const { return impl_->overwritten.load(); }

}  // namespace ocu::media
