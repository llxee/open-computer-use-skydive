#include "media/mf_encoder.h"

#include <windows.h>
#include <codecapi.h>
#include <strmif.h>
#include <mfapi.h>
#include <mferror.h>
#include <mfidl.h>
#include <mfobjects.h>
#include <mftransform.h>
#include <wrl/client.h>

#include <algorithm>
#include <cstring>
#include <utility>

#include "win/win_util.h"

namespace ocu::media {

using Microsoft::WRL::ComPtr;

namespace {

constexpr DWORD kOutputBufferBytes = 4u << 20;  // 4 MiB reusable output buffer

inline UINT64 PackSize(uint32_t high, uint32_t low) {
    return (static_cast<UINT64>(high) << 32) | static_cast<UINT64>(low);
}

bool SetCodecU32(ICodecAPI* api, const GUID& key, uint32_t value) {
    if (api == nullptr) return false;
    VARIANT var;
    VariantInit(&var);
    var.vt = VT_UI4;
    var.ulVal = value;
    return SUCCEEDED(api->SetValue(&key, &var));
}

bool SetCodecBool(ICodecAPI* api, const GUID& key, bool value) {
    if (api == nullptr) return false;
    VARIANT var;
    VariantInit(&var);
    var.vt = VT_BOOL;
    var.boolVal = value ? VARIANT_TRUE : VARIANT_FALSE;
    return SUCCEEDED(api->SetValue(&key, &var));
}

std::vector<ComPtr<IMFActivate>> EnumerateEncoders(UINT32 flags) {
    MFT_REGISTER_TYPE_INFO inputType{MFMediaType_Video, MFVideoFormat_NV12};
    MFT_REGISTER_TYPE_INFO outputType{MFMediaType_Video, MFVideoFormat_H264};
    IMFActivate** activates = nullptr;
    UINT32 count = 0;
    std::vector<ComPtr<IMFActivate>> result;
    const HRESULT hr = MFTEnumEx(MFT_CATEGORY_VIDEO_ENCODER, flags, &inputType, &outputType,
                                 &activates, &count);
    if (SUCCEEDED(hr) && activates != nullptr) {
        for (UINT32 i = 0; i < count; ++i) {
            ComPtr<IMFActivate> act;
            act.Attach(activates[i]);
            if (act) result.push_back(std::move(act));
        }
        CoTaskMemFree(activates);
    }
    return result;
}

constexpr UINT32 kSoftwareEnumFlags =
    MFT_ENUM_FLAG_SYNCMFT | MFT_ENUM_FLAG_ASYNCMFT | MFT_ENUM_FLAG_LOCALMFT | MFT_ENUM_FLAG_SORTANDFILTER;
constexpr UINT32 kHardwareEnumFlags = MFT_ENUM_FLAG_HARDWARE | MFT_ENUM_FLAG_SORTANDFILTER;

HRESULT CreateVideoMediaType(const GUID& subtype, int width, int height, int fps, int bitrateKbps,
                             bool isInput, ComPtr<IMFMediaType>& out) {
    ComPtr<IMFMediaType> type;
    HRESULT hr = MFCreateMediaType(&type);
    if (FAILED(hr)) return hr;
    hr = type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    if (FAILED(hr)) return hr;
    hr = type->SetGUID(MF_MT_SUBTYPE, subtype);
    if (FAILED(hr)) return hr;
    hr = type->SetUINT64(MF_MT_FRAME_SIZE, PackSize(static_cast<uint32_t>(width), static_cast<uint32_t>(height)));
    if (FAILED(hr)) return hr;
    hr = type->SetUINT64(MF_MT_FRAME_RATE, PackSize(static_cast<uint32_t>(fps), 1));
    if (FAILED(hr)) return hr;
    hr = type->SetUINT64(MF_MT_PIXEL_ASPECT_RATIO, PackSize(1, 1));
    if (FAILED(hr)) return hr;
    hr = type->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    if (FAILED(hr)) return hr;
    if (isInput) {
        type->SetUINT32(MF_MT_DEFAULT_STRIDE, static_cast<UINT32>(width));
        type->SetUINT32(MF_MT_VIDEO_NOMINAL_RANGE, MFNominalRange_16_235);
        type->SetUINT32(MF_MT_YUV_MATRIX, MFVideoTransferMatrix_BT709);
    } else {
        type->SetUINT32(MF_MT_AVG_BITRATE, static_cast<UINT32>(bitrateKbps) * 1000u);
        type->SetUINT32(MF_MT_MPEG2_PROFILE, eAVEncH264VProfile_Main);
    }
    out = type;
    return S_OK;
}

// ---- Annex-B / AVCC helpers -------------------------------------------------

size_t FindStartCode(const uint8_t* data, size_t len, size_t from) {
    for (size_t i = from; i + 3 <= len; ++i) {
        if (i + 4 <= len && data[i] == 0 && data[i + 1] == 0 && data[i + 2] == 0 && data[i + 3] == 1) {
            return i;
        }
        if (data[i] == 0 && data[i + 1] == 0 && data[i + 2] == 1) {
            return i;
        }
    }
    return len;
}

struct NalSpan {
    const uint8_t* data = nullptr;
    size_t size = 0;
};

// Splits an AU into NAL units. Handles Annex-B start codes and AVCC
// (4-byte big-endian length prefixes). Returns false on malformed AVCC.
bool SplitNalUnits(const uint8_t* data, size_t len, bool& wasAnnexB, std::vector<NalSpan>& out) {
    out.clear();
    if (data == nullptr || len == 0) return true;
    const bool annexB = (len >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 0 && data[3] == 1) ||
                        (len >= 3 && data[0] == 0 && data[1] == 0 && data[2] == 1);
    wasAnnexB = annexB;
    if (annexB) {
        size_t pos = 0;
        while (pos + 3 <= len) {
            size_t startData = 0;
            if (pos + 4 <= len && data[pos] == 0 && data[pos + 1] == 0 && data[pos + 2] == 0 &&
                data[pos + 3] == 1) {
                startData = pos + 4;
            } else if (data[pos] == 0 && data[pos + 1] == 0 && data[pos + 2] == 1) {
                startData = pos + 3;
            } else {
                ++pos;
                continue;
            }
            const size_t next = FindStartCode(data, len, startData);
            if (next > startData) {
                out.push_back({data + startData, next - startData});
            }
            pos = next;
        }
        return true;
    }
    // AVCC: sequence of [u32 big-endian length][NAL bytes].
    size_t pos = 0;
    while (pos < len) {
        if (pos + 4 > len) return false;
        const size_t n = (static_cast<size_t>(data[pos]) << 24) |
                         (static_cast<size_t>(data[pos + 1]) << 16) |
                         (static_cast<size_t>(data[pos + 2]) << 8) |
                         static_cast<size_t>(data[pos + 3]);
        pos += 4;
        if (n == 0 || pos + n > len) return false;
        out.push_back({data + pos, n});
        pos += n;
    }
    return true;
}

void AppendAnnexBNal(std::vector<uint8_t>& out, const uint8_t* nal, size_t size) {
    static constexpr uint8_t kStartCode[4] = {0, 0, 0, 1};
    out.insert(out.end(), kStartCode, kStartCode + 4);
    out.insert(out.end(), nal, nal + size);
}

}  // namespace

struct MfH264Encoder::Impl {
    bool mfStarted = false;
    bool initialized = false;
    bool isHardware = false;
    int width = 0;
    int height = 0;
    int fps = 0;
    int bitrateKbps = 0;

    ComPtr<IMFTransform> mft;
    ComPtr<ICodecAPI> codecApi;
    ComPtr<IMFSample> outSample;
    ComPtr<IMFMediaBuffer> outBuffer;
    bool providesSamples = false;

    // Hardware path resources.
    ComPtr<IMFDXGIDeviceManager> dxgiManager;
    ComPtr<ID3D11Texture2D> nv12Texture;
    ComPtr<ID3D11DeviceContext> d3dContext;

    // Cached SPS/PPS in Annex-B form (with start codes), prepended to IDRs.
    std::vector<uint8_t> spsPps;
    std::string lastError;

    void ReleaseTransform() {
        if (mft) {
            mft->ProcessMessage(MFT_MESSAGE_COMMAND_FLUSH, 0);
            mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_STREAMING, 0);
        }
        outSample.Reset();
        outBuffer.Reset();
        codecApi.Reset();
        nv12Texture.Reset();
        d3dContext.Reset();
        dxgiManager.Reset();
        mft.Reset();
        initialized = false;
        isHardware = false;
        providesSamples = false;
        spsPps.clear();
    }
};

MfH264Encoder::MfH264Encoder() : impl_(std::make_unique<Impl>()) {}

MfH264Encoder::~MfH264Encoder() { Shutdown(); }

bool HasSynchronousMft(const std::vector<ComPtr<IMFActivate>>& activates) {
    for (const auto& activate : activates) {
        UINT32 asyncFlag = 0;
        if (activate &&
            SUCCEEDED(activate->GetUINT32(MF_TRANSFORM_ASYNC, &asyncFlag)) && asyncFlag != 0) {
            continue;
        }
        ComPtr<IMFTransform> mft;
        if (FAILED(activate->ActivateObject(IID_PPV_ARGS(&mft))) || !mft) continue;
        ComPtr<IMFAttributes> attrs;
        if (SUCCEEDED(mft->GetAttributes(&attrs)) && attrs) {
            asyncFlag = 0;
            if (SUCCEEDED(attrs->GetUINT32(MF_TRANSFORM_ASYNC, &asyncFlag)) && asyncFlag != 0) {
                continue;
            }
        }
        return true;
    }
    return false;
}

EncoderProbe MfH264Encoder::Probe() {
    EncoderProbe probe;
    const auto hw = EnumerateEncoders(kHardwareEnumFlags);
    const auto sw = EnumerateEncoders(kSoftwareEnumFlags);
    probe.hardwareEnumerated = !hw.empty();
    probe.softwareEnumerated = !sw.empty();
    probe.hasHardware = HasSynchronousMft(hw);
    probe.hasSoftware = HasSynchronousMft(sw);
    return probe;
}

bool MfH264Encoder::valid() const { return impl_ && impl_->initialized; }

bool MfH264Encoder::hardware() const { return impl_ && impl_->isHardware; }

namespace {

void CacheSequenceHeader(const ComPtr<IMFMediaType>& mediaType, std::vector<uint8_t>& spsPps) {
    if (!mediaType) return;
    UINT32 blobSize = 0;
    if (FAILED(mediaType->GetBlobSize(MF_MT_MPEG_SEQUENCE_HEADER, &blobSize)) || blobSize == 0) return;
    std::vector<uint8_t> blob(blobSize);
    if (FAILED(mediaType->GetBlob(MF_MT_MPEG_SEQUENCE_HEADER, blob.data(), blobSize, nullptr))) return;
    bool annexB = false;
    std::vector<NalSpan> nals;
    if (!SplitNalUnits(blob.data(), blob.size(), annexB, nals)) return;
    std::vector<uint8_t> found;
    for (const auto& nal : nals) {
        if (nal.size == 0) continue;
        const uint8_t type = nal.data[0] & 0x1F;
        if (type == 7 || type == 8) AppendAnnexBNal(found, nal.data, nal.size);
    }
    if (!found.empty()) spsPps = std::move(found);
}

}  // namespace

bool MfH264Encoder::Initialize(bool preferHardware, int width, int height, int fps, int bitrateKbps,
                               ID3D11Device* d3dDevice, std::string& err) {
    err.clear();
    if (impl_->initialized) return true;
    if (width <= 0 || height <= 0 || fps <= 0 || bitrateKbps <= 0) {
        err = "invalid encoder dimensions or parameters";
        return false;
    }
    if (!impl_->mfStarted) {
        const HRESULT hr = MFStartup(MF_VERSION, MFSTARTUP_LITE);
        if (FAILED(hr)) {
            err = win::FormatWinError(hr, "MFStartup");
            return false;
        }
        impl_->mfStarted = true;
    }

    // Hardware first (when requested), then software fallback.
    const bool attempts[2] = {preferHardware, false};
    int attemptCount = preferHardware ? 2 : 1;
    std::string hardwareFailure;

    for (int attempt = 0; attempt < attemptCount; ++attempt) {
        const bool wantHardware = attempts[attempt];
        if (attempt == 1 && !preferHardware) break;
        auto activates = EnumerateEncoders(wantHardware ? kHardwareEnumFlags : kSoftwareEnumFlags);
        if (activates.empty()) {
            if (wantHardware) {
                hardwareFailure = "no hardware H.264 encoder MFT enumerated";
            } else if (hardwareFailure.empty()) {
                hardwareFailure = "no software H.264 encoder MFT enumerated";
            }
            continue;
        }
        if (wantHardware && d3dDevice == nullptr) {
            hardwareFailure = "no D3D11 device for hardware encoder";
            continue;
        }
        for (auto& activate : activates) {
            // Skip async MFTs (not supported by this synchronous transform loop).
            UINT32 asyncFlag = 0;
            if (SUCCEEDED(activate->GetUINT32(MF_TRANSFORM_ASYNC, &asyncFlag)) && asyncFlag != 0) {
                if (wantHardware) hardwareFailure = "only async hardware encoder MFTs available";
                continue;
            }
            ComPtr<IMFTransform> mft;
            HRESULT hr = activate->ActivateObject(IID_PPV_ARGS(&mft));
            if (FAILED(hr) || !mft) {
                if (wantHardware) hardwareFailure = win::FormatWinError(hr, "ActivateObject(hw)");
                continue;
            }
            ComPtr<IMFAttributes> attrs;
            if (SUCCEEDED(mft->GetAttributes(&attrs)) && attrs) {
                asyncFlag = 0;
                if (SUCCEEDED(attrs->GetUINT32(MF_TRANSFORM_ASYNC, &asyncFlag)) && asyncFlag != 0) {
                    if (wantHardware) hardwareFailure = "hardware encoder MFT is async";
                    continue;
                }
            }

            ComPtr<IMFDXGIDeviceManager> dxgiManager;
            ComPtr<ID3D11Texture2D> nv12Texture;
            ComPtr<ID3D11DeviceContext> context;
            if (wantHardware) {
                UINT resetToken = 0;
                hr = MFCreateDXGIDeviceManager(&resetToken, &dxgiManager);
                if (SUCCEEDED(hr) && dxgiManager) hr = dxgiManager->ResetDevice(d3dDevice, resetToken);
                if (SUCCEEDED(hr) && dxgiManager) {
                    // ulParam must be the IMFDXGIDeviceManager pointer, not the
                    // reset token (Windows Media Foundation contract).
                    hr = mft->ProcessMessage(
                        MFT_MESSAGE_SET_D3D_MANAGER,
                        reinterpret_cast<ULONG_PTR>(dxgiManager.Get()));
                }
                if (FAILED(hr)) {
                    hardwareFailure = win::FormatWinError(hr, "hardware encoder D3D manager");
                    continue;
                }
                D3D11_TEXTURE2D_DESC desc{};
                desc.Width = static_cast<UINT>(width);
                desc.Height = static_cast<UINT>(height);
                desc.MipLevels = 1;
                desc.ArraySize = 1;
                desc.Format = DXGI_FORMAT_NV12;
                desc.SampleDesc.Count = 1;
                desc.Usage = D3D11_USAGE_DEFAULT;
                hr = d3dDevice->CreateTexture2D(&desc, nullptr, &nv12Texture);
                if (FAILED(hr) || !nv12Texture) {
                    hardwareFailure = win::FormatWinError(hr, "CreateTexture2D(NV12)");
                    continue;
                }
                d3dDevice->GetImmediateContext(&context);
                if (!context) {
                    hardwareFailure = "no D3D11 immediate context";
                    continue;
                }
            }

            ComPtr<IMFMediaType> inType;
            ComPtr<IMFMediaType> outType;
            hr = CreateVideoMediaType(MFVideoFormat_NV12, width, height, fps, bitrateKbps, true, inType);
            if (SUCCEEDED(hr)) {
                hr = CreateVideoMediaType(MFVideoFormat_H264, width, height, fps, bitrateKbps, false, outType);
            }
            if (FAILED(hr) || !inType || !outType) {
                if (wantHardware) hardwareFailure = win::FormatWinError(hr, "CreateVideoMediaType");
                continue;
            }

            hr = mft->SetOutputType(0, outType.Get(), 0);
            if (SUCCEEDED(hr)) hr = mft->SetInputType(0, inType.Get(), 0);
            if (FAILED(hr)) {
                // Some MFTs require input type first.
                mft->SetOutputType(0, nullptr, 0);
                mft->SetInputType(0, nullptr, 0);
                hr = mft->SetInputType(0, inType.Get(), 0);
                if (SUCCEEDED(hr)) hr = mft->SetOutputType(0, outType.Get(), 0);
            }
            if (FAILED(hr)) {
                if (wantHardware) hardwareFailure = win::FormatWinError(hr, "encoder SetInput/OutputType");
                continue;
            }

            ComPtr<ICodecAPI> codecApi;
            if (SUCCEEDED(mft->QueryInterface(IID_PPV_ARGS(&codecApi)))) {
                // Best-effort configuration; unsupported properties are ignored.
                SetCodecU32(codecApi.Get(), CODECAPI_AVEncMPVGOPSize, static_cast<uint32_t>(fps * 2));
                SetCodecU32(codecApi.Get(), CODECAPI_AVEncMPVDefaultBPictureCount, 0);
                SetCodecBool(codecApi.Get(), CODECAPI_AVLowLatencyMode, true);
                SetCodecU32(codecApi.Get(), CODECAPI_AVEncCommonRateControlMode,
                            eAVEncCommonRateControlMode_CBR);
                SetCodecU32(codecApi.Get(), CODECAPI_AVEncCommonMeanBitRate,
                            static_cast<uint32_t>(bitrateKbps) * 1000u);
                SetCodecU32(codecApi.Get(), CODECAPI_AVEncCommonMaxBitRate,
                            static_cast<uint32_t>(bitrateKbps) * 1000u);
            }

            MFT_OUTPUT_STREAM_INFO streamInfo{};
            hr = mft->GetOutputStreamInfo(0, &streamInfo);
            if (FAILED(hr)) {
                if (wantHardware) hardwareFailure = win::FormatWinError(hr, "GetOutputStreamInfo");
                continue;
            }
            const bool providesSamples = (streamInfo.dwFlags & MFT_OUTPUT_STREAM_PROVIDES_SAMPLES) != 0;
            ComPtr<IMFSample> outSample;
            ComPtr<IMFMediaBuffer> outBuffer;
            if (!providesSamples) {
                DWORD bufSize = std::max<DWORD>(streamInfo.cbSize, kOutputBufferBytes);
                hr = MFCreateMemoryBuffer(bufSize, &outBuffer);
                if (SUCCEEDED(hr)) hr = MFCreateSample(&outSample);
                if (SUCCEEDED(hr) && outSample) hr = outSample->AddBuffer(outBuffer.Get());
                if (FAILED(hr)) {
                    if (wantHardware) hardwareFailure = win::FormatWinError(hr, "create output sample");
                    continue;
                }
            }

            hr = mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
            if (SUCCEEDED(hr)) hr = mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
            if (FAILED(hr)) {
                if (wantHardware) hardwareFailure = win::FormatWinError(hr, "encoder start streaming");
                continue;
            }

            // Capture SPS/PPS from the negotiated output type if provided out-of-band.
            std::vector<uint8_t> spsPps;
            ComPtr<IMFMediaType> actualOut;
            if (SUCCEEDED(mft->GetOutputCurrentType(0, &actualOut))) {
                CacheSequenceHeader(actualOut, spsPps);
            }

            impl_->ReleaseTransform();
            impl_->mft = mft;
            impl_->codecApi = codecApi;
            impl_->outSample = outSample;
            impl_->outBuffer = outBuffer;
            impl_->providesSamples = providesSamples;
            impl_->dxgiManager = dxgiManager;
            impl_->nv12Texture = nv12Texture;
            impl_->d3dContext = context;
            impl_->spsPps = std::move(spsPps);
            impl_->isHardware = wantHardware;
            impl_->width = width;
            impl_->height = height;
            impl_->fps = fps;
            impl_->bitrateKbps = bitrateKbps;
            impl_->initialized = true;
            impl_->lastError.clear();
            return true;
        }
    }

    err = hardwareFailure.empty() ? "no usable H.264 encoder MFT" : hardwareFailure;
    if (!impl_->initialized) {
        // Keep MF alive; Shutdown will balance MFStartup.
    }
    return false;
}

bool MfH264Encoder::SetBitrateKbps(int bitrateKbps) {
    if (!impl_ || !impl_->initialized || bitrateKbps <= 0) return false;
    bool ok = false;
    if (impl_->codecApi) {
        ok = SetCodecU32(impl_->codecApi.Get(), CODECAPI_AVEncCommonMeanBitRate,
                         static_cast<uint32_t>(bitrateKbps) * 1000u) ||
             ok;
        SetCodecU32(impl_->codecApi.Get(), CODECAPI_AVEncCommonMaxBitRate,
                    static_cast<uint32_t>(bitrateKbps) * 1000u);
    }
    if (ok) impl_->bitrateKbps = bitrateKbps;
    return ok;
}

namespace {

bool DrainOutputs(ComPtr<IMFTransform>& mft, bool providesSamples,
                  const ComPtr<IMFSample>& outSample, std::vector<uint8_t>& raw, bool& produced,
                  std::string& err) {
    for (int guard = 0; guard < 128; ++guard) {
        MFT_OUTPUT_DATA_BUFFER dataBuf{};
        dataBuf.dwStreamID = 0;
        if (!providesSamples) {
            dataBuf.pSample = outSample.Get();
        }
        DWORD status = 0;
        HRESULT hr = mft->ProcessOutput(0, 1, &dataBuf, &status);
        if (hr == MF_E_TRANSFORM_NEED_MORE_INPUT) return true;
        if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
            // Output type changed; caller's spsPps cache is refreshed via the
            // sequence header on the new type (handled by caller loop below).
            ComPtr<IMFMediaType> newType;
            HRESULT h2 = mft->GetOutputAvailableType(0, 0, &newType);
            if (FAILED(h2) || !newType) {
                err = win::FormatWinError(h2, "GetOutputAvailableType");
                return false;
            }
            h2 = mft->SetOutputType(0, newType.Get(), 0);
            if (FAILED(h2)) {
                err = win::FormatWinError(h2, "SetOutputType after stream change");
                return false;
            }
            continue;
        }
        if (FAILED(hr)) {
            err = win::FormatWinError(hr, "ProcessOutput");
            return false;
        }
        IMFSample* sample = providesSamples ? dataBuf.pSample : outSample.Get();
        if (sample != nullptr) {
            ComPtr<IMFMediaBuffer> contiguous;
            if (SUCCEEDED(sample->ConvertToContiguousBuffer(&contiguous)) && contiguous) {
                BYTE* ptr = nullptr;
                DWORD len = 0;
                if (SUCCEEDED(contiguous->Lock(&ptr, nullptr, &len))) {
                    if (len > 0 && ptr != nullptr) {
                        raw.insert(raw.end(), ptr, ptr + len);
                        produced = true;
                    }
                    contiguous->Unlock();
                }
            }
        }
        if (providesSamples && dataBuf.pSample != nullptr) dataBuf.pSample->Release();
        if (dataBuf.pEvents != nullptr) dataBuf.pEvents->Release();
        if (sample == nullptr && dataBuf.pEvents == nullptr) return true;
    }
    err = "encoder output loop did not converge";
    return false;
}

// Converts a raw encoded AU (Annex-B or AVCC) into Annex-B. Extracts/caches
// SPS (type 7) and PPS (type 8); prepends cached SPS/PPS before IDR AUs.
bool ConvertAuToAnnexB(const uint8_t* data, size_t len, std::vector<uint8_t>& spsPps,
                      std::vector<uint8_t>& outAu, bool& isKeyframe) {
    bool wasAnnexB = false;
    std::vector<NalSpan> nals;
    if (!SplitNalUnits(data, len, wasAnnexB, nals)) return false;
    std::vector<uint8_t> localSpsPps;
    std::vector<uint8_t> body;
    bool keyframe = false;
    for (const auto& nal : nals) {
        if (nal.size == 0) continue;
        const uint8_t type = nal.data[0] & 0x1F;
        if (type == 7 || type == 8) {
            AppendAnnexBNal(localSpsPps, nal.data, nal.size);
            continue;
        }
        if (type == 5) keyframe = true;
        AppendAnnexBNal(body, nal.data, nal.size);
    }
    if (!localSpsPps.empty()) spsPps = std::move(localSpsPps);
    outAu.clear();
    if (body.empty()) {
        isKeyframe = false;
        return false;
    }
    if (keyframe && !spsPps.empty()) {
        outAu.insert(outAu.end(), spsPps.begin(), spsPps.end());
    }
    outAu.insert(outAu.end(), body.begin(), body.end());
    isKeyframe = keyframe;
    return true;
}

}  // namespace

bool MfH264Encoder::Encode(const uint8_t* nv12, size_t nv12Size, uint64_t ptsUs, int64_t duration100ns,
                           bool forceKeyframe, bool& producedOutput, std::vector<uint8_t>& annexB,
                           bool& isKeyframe, std::string& err) {
    producedOutput = false;
    isKeyframe = false;
    annexB.clear();
    err.clear();
    if (!impl_ || !impl_->initialized || !impl_->mft) {
        err = "encoder not initialized";
        return false;
    }
    const size_t expectedSize =
        static_cast<size_t>(impl_->width) * static_cast<size_t>(impl_->height) * 3 / 2;
    if (nv12 == nullptr || nv12Size < expectedSize) {
        err = "invalid NV12 input buffer";
        return false;
    }
    if (forceKeyframe && impl_->codecApi) {
        SetCodecU32(impl_->codecApi.Get(), CODECAPI_AVEncVideoForceKeyFrame, 1);
    }

    ComPtr<IMFSample> inSample;
    HRESULT hr = MFCreateSample(&inSample);
    if (FAILED(hr)) {
        err = win::FormatWinError(hr, "MFCreateSample");
        return false;
    }
    inSample->SetSampleTime(static_cast<LONGLONG>(ptsUs) * 10);
    inSample->SetSampleDuration(static_cast<LONGLONG>(duration100ns));

    if (impl_->isHardware) {
        if (!impl_->d3dContext || !impl_->nv12Texture) {
            err = "hardware encoder resources missing";
            return false;
        }
        impl_->d3dContext->UpdateSubresource(impl_->nv12Texture.Get(), 0, nullptr, nv12,
                                             static_cast<UINT>(impl_->width),
                                             static_cast<UINT>(impl_->width * impl_->height));
        ComPtr<IMFMediaBuffer> surfaceBuffer;
        hr = MFCreateDXGISurfaceBuffer(__uuidof(ID3D11Texture2D), impl_->nv12Texture.Get(), 0, FALSE,
                                       &surfaceBuffer);
        if (FAILED(hr) || !surfaceBuffer) {
            err = win::FormatWinError(hr, "MFCreateDXGISurfaceBuffer");
            return false;
        }
        hr = inSample->AddBuffer(surfaceBuffer.Get());
        if (FAILED(hr)) {
            err = win::FormatWinError(hr, "AddBuffer");
            return false;
        }
    } else {
        ComPtr<IMFMediaBuffer> buffer;
        hr = MFCreateMemoryBuffer(static_cast<DWORD>(expectedSize), &buffer);
        if (FAILED(hr) || !buffer) {
            err = win::FormatWinError(hr, "MFCreateMemoryBuffer");
            return false;
        }
        BYTE* dst = nullptr;
        hr = buffer->Lock(&dst, nullptr, nullptr);
        if (FAILED(hr) || dst == nullptr) {
            err = win::FormatWinError(hr, "buffer Lock");
            return false;
        }
        std::memcpy(dst, nv12, expectedSize);
        buffer->Unlock();
        buffer->SetCurrentLength(static_cast<DWORD>(expectedSize));
        hr = inSample->AddBuffer(buffer.Get());
        if (FAILED(hr)) {
            err = win::FormatWinError(hr, "AddBuffer");
            return false;
        }
    }

    std::vector<uint8_t> raw;
    bool produced = false;
    // ProcessInput may refuse the first frame until outputs are drained.
    for (int attempt = 0; attempt < 8; ++attempt) {
        hr = impl_->mft->ProcessInput(0, inSample.Get(), 0);
        if (hr == MF_E_NOTACCEPTING) {
            if (!DrainOutputs(impl_->mft, impl_->providesSamples, impl_->outSample, raw, produced, err)) {
                return false;
            }
            continue;
        }
        if (FAILED(hr)) {
            err = win::FormatWinError(hr, "ProcessInput");
            return false;
        }
        break;
    }
    if (FAILED(hr)) {
        err = win::FormatWinError(hr, "ProcessInput not accepted");
        return false;
    }
    if (!DrainOutputs(impl_->mft, impl_->providesSamples, impl_->outSample, raw, produced, err)) {
        return false;
    }
    if (!produced || raw.empty()) {
        producedOutput = false;
        return true;
    }
    if (!ConvertAuToAnnexB(raw.data(), raw.size(), impl_->spsPps, annexB, isKeyframe)) {
        producedOutput = false;
        return true;
    }
    producedOutput = true;
    return true;
}

void MfH264Encoder::Shutdown() {
    if (!impl_) return;
    impl_->ReleaseTransform();
    if (impl_->mfStarted) {
        MFShutdown();
        impl_->mfStarted = false;
    }
    impl_->initialized = false;
}

}  // namespace ocu::media
