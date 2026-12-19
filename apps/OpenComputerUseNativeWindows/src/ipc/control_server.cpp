#include "ipc/control_server.h"

#include <windows.h>
#include <wincodec.h>
#include <wrl/client.h>

#include <winrt/Windows.Graphics.Capture.h>

#include <algorithm>
#include <initializer_list>
#include <string>
#include <string_view>
#include <vector>

#include "media/convert.h"
#include "media/image_tap.h"
#include "media/media_session.h"
#include "media/mf_encoder.h"
#include "version.h"
#include "win/win_util.h"

namespace ocu {

using ipc::FrameHeader;
using ipc::FrameReadError;
using ipc::ReadStatus;
using json::Value;

namespace {

Value DetailsReason(const std::string& reason) {
    Value details = Value::MakeObject();
    details.Set("reason", Value::MakeString(reason));
    return details;
}

Value DetailsField(const std::string& field) {
    Value details = Value::MakeObject();
    details.Set("field", Value::MakeString(field));
    return details;
}

bool CheckAllowedKeys(const Value& object, std::initializer_list<std::string_view> allowed,
                      std::string& badKey) {
    for (const auto& member : object.members()) {
        bool ok = false;
        for (const auto key : allowed) {
            if (member.first == key) {
                ok = true;
                break;
            }
        }
        if (!ok) {
            badKey = member.first;
            return false;
        }
    }
    return true;
}

bool CheckEmptyParams(const Value& params, std::string& badKey) {
    if (params.members().empty()) return true;
    badKey = params.members().front().first;
    return false;
}

Value MakeStringArray(const std::vector<std::string>& values) {
    Value arr = Value::MakeArray();
    for (const auto& value : values) arr.Push(Value::MakeString(value));
    return arr;
}

Value MakeParamsObject() {
    Value params = Value::MakeObject();
    params.Set("fpsMax", Value::MakeInt(kFpsMax));
    params.Set("maxLongEdge", Value::MakeInt(kMaxLongEdge));
    params.Set("bitrateKbpsMin", Value::MakeInt(kBitrateKbpsMin));
    params.Set("bitrateKbpsMax", Value::MakeInt(kBitrateKbpsMax));
    params.Set("gopSeconds", Value::MakeInt(kGopSeconds));
    params.Set("bFrames", Value::MakeBool(false));
    // Additive cost-control params (H-1). Legacy fields above are unchanged.
    params.Set("fpsMin", Value::MakeInt(media::kMaxFpsMin));
    params.Set("scalePercentMin", Value::MakeInt(media::kScalePercentMin));
    params.Set("scalePercentMax", Value::MakeInt(media::kScalePercentMax));
    params.Set("scalePercentStep", Value::MakeInt(media::kScalePercentStep));
    params.Set("captureConfigure", Value::MakeBool(true));
    return params;
}

Value MakeRequestedParams(const media::SessionStatus& st) {
    Value requested = Value::MakeObject();
    requested.Set("width", Value::MakeInt(st.width));
    requested.Set("height", Value::MakeInt(st.height));
    requested.Set("fps", Value::MakeInt(st.requestedFps));
    requested.Set("maxFps", Value::MakeInt(st.requestedMaxFps));
    requested.Set("scalePercent", Value::MakeInt(st.requestedScalePercent));
    requested.Set("bitrateKbps", Value::MakeInt(st.requestedBitrateKbps));
    if (st.imageTap) requested.Set("bufferMinFps", Value::MakeInt(st.bufferMinFps));
    return requested;
}

Value MakeActualParams(const media::SessionStatus& st) {
    Value actual = Value::MakeObject();
    actual.Set("width", Value::MakeInt(st.width));
    actual.Set("height", Value::MakeInt(st.height));
    actual.Set("fps", Value::MakeInt(st.fps));
    actual.Set("maxFps", Value::MakeInt(st.maxFps));
    actual.Set("scalePercent", Value::MakeInt(st.scalePercent));
    actual.Set("bitrateKbps", Value::MakeInt(st.bitrateKbps));
    actual.Set("sourceWidth", Value::MakeInt(st.sourceWidth));
    actual.Set("sourceHeight", Value::MakeInt(st.sourceHeight));
    actual.Set("measuredFps", Value::MakeInt(st.measuredFps));
    actual.Set("skippedFrames", Value::MakeInt(static_cast<int64_t>(st.skippedFrames)));
    actual.Set("droppedFrames", Value::MakeInt(static_cast<int64_t>(st.droppedFrames)));
    if (st.imageTap) {
        actual.Set("bufferMinFps", Value::MakeInt(st.bufferMinFps));
        actual.Set("imageTapEncoded", Value::MakeInt(static_cast<int64_t>(st.imageTapEncoded)));
        actual.Set("imageTapDropped", Value::MakeInt(static_cast<int64_t>(st.imageTapDropped)));
    }
    return actual;
}

bool ProbeWicFactory() {
    Microsoft::WRL::ComPtr<IWICImagingFactory> factory;
    const HRESULT hr = CoCreateInstance(CLSID_WICImagingFactory, nullptr, CLSCTX_INPROC_SERVER,
                                        IID_PPV_ARGS(factory.GetAddressOf()));
    return SUCCEEDED(hr) && factory != nullptr;
}

Value MakeUnavailableCapability(const char* reason) {
    Value v = Value::MakeObject();
    v.Set("status", Value::MakeString("unavailable"));
    v.Set("reason", Value::MakeString(reason));
    return v;
}

}  // namespace

ControlServer::ControlServer(ipc::PipeChannel& controlPipe, ipc::PipeChannel& mediaPipe,
                             ControlServerConfig config)
    : control_(controlPipe), media_(mediaPipe), config_(std::move(config)) {}

ControlServer::~ControlServer() {
    shuttingDown_.store(true);
    if (session_) {
        session_->Stop();
        session_.reset();
    }
    if (controlThreadHandle_ != nullptr) {
        CloseHandle(static_cast<HANDLE>(controlThreadHandle_));
        controlThreadHandle_ = nullptr;
    }
}

bool ControlServer::SendControlJson(const json::Value& message) {
    const std::string text = json::Dump(message);
    if (text.size() > ipc::kMaxControlPayload) return false;
    // Sequence allocation and pipe write must be atomic: control responses and
    // capture.interrupted notifications can be produced from different threads,
    // and the runtime requires contiguous in-order helper->runtime sequences.
    bool ok = false;
    {
        std::lock_guard<std::mutex> lock(controlWriteMutex_);
        const uint64_t seq = controlSendSeq_.fetch_add(1) + 1;
        std::string err;
        ok = control_.WriteFrame(ipc::kFrameTypeControl, 0, seq, text.data(), text.size(), err);
    }
    if (!ok) {
        OnControlPipeFailed();
        return false;
    }
    return true;
}

bool ControlServer::SendResponse(uint64_t id, const json::Value& result) {
    if (id == 0) return false;
    Value msg = Value::MakeObject();
    msg.Set("id", Value::MakeInt(static_cast<int64_t>(id)));
    msg.Set("result", result);
    return SendControlJson(msg);
}

bool ControlServer::SendError(uint64_t id, const std::string& ocuCode, const std::string& message,
                              const json::Value& details) {
    if (id == 0) return false;
    Value error = Value::MakeObject();
    error.Set("ocuCode", Value::MakeString(ocuCode));
    error.Set("message", Value::MakeString(message));
    error.Set("details", details.isObject() ? details : Value::MakeObject());
    Value msg = Value::MakeObject();
    msg.Set("id", Value::MakeInt(static_cast<int64_t>(id)));
    msg.Set("error", error);
    return SendControlJson(msg);
}

bool ControlServer::SendNotification(const std::string& method, const json::Value& params) {
    Value msg = Value::MakeObject();
    msg.Set("method", Value::MakeString(method));
    msg.Set("params", params);
    return SendControlJson(msg);
}

void ControlServer::OnControlPipeFailed() {
    if (shuttingDown_.load()) return;
    shutdownRequested_.store(true);
    if (controlThreadHandle_ != nullptr) {
        CancelSynchronousIo(static_cast<HANDLE>(controlThreadHandle_));
    }
    control_.Close();
}

Value ControlServer::BuildCapabilities() {
    bool wgcSupported = false;
    try {
        wgcSupported = winrt::Windows::Graphics::Capture::GraphicsCaptureSession::IsSupported();
    } catch (...) {
        wgcSupported = false;
    }
    const bool interactive = win::IsInteractiveDesktop();
    RECT rect{};
    const bool hasPrimaryMonitor = win::PrimaryMonitor(&rect) != nullptr;
    const media::EncoderProbe probe = media::MfH264Encoder::Probe();

    std::vector<std::string> encoders;
    if (probe.hasHardware) encoders.push_back("h264_hw");
    if (probe.hasSoftware) encoders.push_back("h264_sw");

    std::string status = "available";
    std::string reason;
    if (!wgcSupported) {
        status = "unavailable";
        reason = "wgc_unsupported";
    } else if (!interactive) {
        status = "unavailable";
        reason = "not_interactive_session";
    } else if (!hasPrimaryMonitor) {
        status = "unavailable";
        reason = "primary_monitor_unavailable";
    } else if (encoders.empty()) {
        status = "unavailable";
        reason = "no_h264_encoder";
    } else if (!probe.hasHardware) {
        status = "degraded";
        reason = probe.hardwareEnumerated ? "hw_encoder_async_not_supported"
                                          : "hw_encoder_unavailable";
    }

    Value primary = Value::MakeObject();
    primary.Set("status", Value::MakeString(status));
    if (!reason.empty()) primary.Set("reason", Value::MakeString(reason));
    primary.Set("captureBackends", MakeStringArray({"wgc"}));
    primary.Set("encoders", MakeStringArray(encoders));
    primary.Set("params", MakeParamsObject());
    primary.Set("helperVersion", Value::MakeString(kHelperVersion));

    Value video = Value::MakeObject();
    video.Set("primaryMonitor", primary);
    video.Set("window", MakeUnavailableCapability("v0.1_primary_monitor_only"));
    video.Set("desktop", MakeUnavailableCapability("v0.1_primary_monitor_only"));
    video.Set("audio", MakeUnavailableCapability("phase6_not_implemented"));

    Value caps = Value::MakeObject();
    Value mediaObj = Value::MakeObject();
    mediaObj.Set("video", video);
    Value images = Value::MakeObject();
    Value imageTap = Value::MakeObject();
    const bool wicAvailable = ProbeWicFactory();
    imageTap.Set("status", Value::MakeString(wicAvailable ? "available" : "unavailable"));
    if (!wicAvailable) imageTap.Set("reason", Value::MakeString("wic_unavailable"));
    imageTap.Set("scope", Value::MakeString("primaryMonitor"));
    imageTap.Set("format", Value::MakeString("jpeg"));
    imageTap.Set("encoder", Value::MakeString("wic"));
    imageTap.Set("maxImageBytes", Value::MakeInt(static_cast<int64_t>(media::kImageTapMaxMaxBytes)));
    imageTap.Set("defaultImageMaxBytes",
                Value::MakeInt(static_cast<int64_t>(media::kImageTapDefaultMaxBytes)));
    imageTap.Set("qualityMin", Value::MakeInt(media::kImageTapMinQuality));
    imageTap.Set("qualityMax", Value::MakeInt(media::kImageTapMaxQuality));
    imageTap.Set("qualityDefault", Value::MakeInt(media::kImageTapDefaultQuality));
    imageTap.Set("bufferMinFpsMin", Value::MakeInt(media::kBufferMinFpsMin));
    imageTap.Set("bufferMinFpsMax", Value::MakeInt(media::kBufferMinFpsMax));
    imageTap.Set("overlayExclusion", Value::MakeString("unverified"));
    images.Set("tap", imageTap);
    mediaObj.Set("images", images);
    caps.Set("media", mediaObj);
    caps.Set("helperVersion", Value::MakeString(kHelperVersion));
    caps.Set("apiVersion", Value::MakeString(kApiVersion));
    caps.Set("protocolVersion", Value::MakeString(kProtocolVersion));
    return caps;
}

Value ControlServer::BuildStartResult(const media::StartResult& start) {
    media::SessionStatus st;
    st.streaming = true;
    st.width = start.width;
    st.height = start.height;
    st.sourceWidth = start.sourceWidth;
    st.sourceHeight = start.sourceHeight;
    st.scalePercent = start.scalePercent;
    st.maxFps = start.maxFps;
    st.fps = start.fps;
    st.bitrateKbps = start.bitrateKbps;
    st.requestedFps = start.requestedFps;
    st.requestedMaxFps = start.requestedMaxFps;
    st.requestedScalePercent = start.requestedScalePercent;
    st.requestedBitrateKbps = start.requestedBitrateKbps;
    st.imageTap = start.imageTap;
    st.bufferMinFps = start.bufferMinFps;

    Value scope = Value::MakeObject();
    scope.Set("kind", Value::MakeString("primaryMonitor"));

    Value result = BuildStatusResult(st, "streaming");
    result.Set("state", Value::MakeString("streaming"));
    result.Set("scope", scope);
    result.Set("captureBackend", Value::MakeString("wgc"));
    result.Set("encoder", Value::MakeString(start.encoder));
    // Helper-internal QPC origin for runtime latency metrics (not forwarded on
    // ocu.control media.state).
    if (start.baseQpcUs > 0 && start.baseQpcUs <= static_cast<uint64_t>(json::kMaxSafeInteger)) {
        result.Set("baseQpcUs", Value::MakeInt(static_cast<int64_t>(start.baseQpcUs)));
    }
    return result;
}

Value ControlServer::BuildStatusResult(const media::SessionStatus& st, const char* state) {
    Value result = Value::MakeObject();
    result.Set("state", Value::MakeString(state));
    result.Set("requested", MakeRequestedParams(st));
    result.Set("actual", MakeActualParams(st));
    result.Set("measuredFps", Value::MakeInt(st.measuredFps));
    result.Set("skippedFrames", Value::MakeInt(static_cast<int64_t>(st.skippedFrames)));
    result.Set("droppedFrames", Value::MakeInt(static_cast<int64_t>(st.droppedFrames)));
    return result;
}

bool ControlServer::HandleHello(uint64_t id, const json::Value& params, bool& fatalError) {
    fatalError = true;
    std::string badKey;
    if (!CheckAllowedKeys(params, {"token", "protocolVersion", "runtimePid", "clientVersion"},
                          badKey)) {
        SendError(id, "helper/unavailable", "invalid hello params",
                  DetailsReason("unknown_field"));
        return false;
    }
    const Value* tokenValue = params.Find("token");
    if (tokenValue == nullptr || !tokenValue->isString()) {
        SendError(id, "helper/unavailable", "missing or invalid token field",
                  DetailsReason("invalid_hello"));
        return false;
    }
    const Value* versionValue = params.Find("protocolVersion");
    if (versionValue == nullptr || !versionValue->isString()) {
        SendError(id, "helper/unavailable", "missing or invalid protocolVersion field",
                  DetailsReason("invalid_hello"));
        return false;
    }
    if (versionValue->asString() != kProtocolVersion) {
        SendError(id, "helper/version_mismatch", "protocolVersion is not supported",
                  DetailsReason("version_mismatch"));
        return false;
    }
    const Value* pidValue = params.Find("runtimePid");
    if (pidValue != nullptr) {
        if (!pidValue->isInt() || pidValue->asInt() < 0) {
            SendError(id, "helper/unavailable", "invalid runtimePid field",
                      DetailsReason("invalid_hello"));
            return false;
        }
        if (config_.runtimePid != 0 &&
            static_cast<uint64_t>(pidValue->asInt()) != config_.runtimePid) {
            SendError(id, "helper/unavailable", "runtimePid does not match helper environment",
                      DetailsReason("runtime_pid_mismatch"));
            return false;
        }
    }
    const Value* clientVersionValue = params.Find("clientVersion");
    if (clientVersionValue != nullptr && !clientVersionValue->isString()) {
        SendError(id, "helper/unavailable", "invalid clientVersion field",
                  DetailsReason("invalid_hello"));
        return false;
    }
    if (!win::ConstantTimeEquals(tokenValue->asString(), config_.token)) {
        SendError(id, "helper/unavailable", "invalid token", DetailsReason("invalid_token"));
        return false;
    }

    helloDone_.store(true);
    Value result = Value::MakeObject();
    result.Set("helperVersion", Value::MakeString(kHelperVersion));
    result.Set("apiVersion", Value::MakeString(kApiVersion));
    result.Set("protocolVersion", Value::MakeString(kProtocolVersion));
    result.Set("capabilities", BuildCapabilities());
    if (!SendResponse(id, result)) return false;
    fatalError = false;
    return true;
}

void ControlServer::HandleCaptureStart(uint64_t id, const json::Value& params) {
    std::string badKey;
    if (!CheckAllowedKeys(params, {"scope", "options"}, badKey)) {
        SendError(id, "protocol/invalid_params", "unknown capture.start parameter", DetailsField(badKey));
        return;
    }
    const Value* scopeValue = params.Find("scope");
    if (scopeValue == nullptr || !scopeValue->isObject()) {
        SendError(id, "protocol/invalid_params", "scope must be an object", DetailsField("scope"));
        return;
    }
    if (!CheckAllowedKeys(*scopeValue, {"kind"}, badKey)) {
        SendError(id, "protocol/invalid_params", "unknown scope field", DetailsField("scope." + badKey));
        return;
    }
    const Value* kindValue = scopeValue->Find("kind");
    if (kindValue == nullptr || !kindValue->isString()) {
        SendError(id, "protocol/invalid_params", "scope.kind must be a string",
                  DetailsField("scope.kind"));
        return;
    }
    if (kindValue->asString() != "primaryMonitor") {
        SendError(id, "media/unavailable", "only primaryMonitor scope is supported",
                  DetailsReason("unsupported_scope"));
        return;
    }

    media::StartOptions options;
    const Value* optionsValue = params.Find("options");
    if (optionsValue != nullptr) {
        if (!optionsValue->isObject()) {
            SendError(id, "protocol/invalid_params", "options must be an object",
                      DetailsField("options"));
            return;
        }
        for (const auto& member : optionsValue->members()) {
            const std::string& key = member.first;
            const Value& v = member.second;
            if (key == "fps") {
                if (!v.isInt() || v.asInt() < 1 || v.asInt() > kFpsMax) {
                    SendError(id, "protocol/invalid_params", "options.fps must be an integer 1..30",
                              DetailsField("options.fps"));
                    return;
                }
                options.fps = static_cast<int>(v.asInt());
            } else if (key == "bitrateKbps") {
                if (!v.isInt() || v.asInt() < kBitrateKbpsMin || v.asInt() > kBitrateKbpsMax) {
                    SendError(id, "protocol/invalid_params",
                              "options.bitrateKbps must be an integer 4000..6000",
                              DetailsField("options.bitrateKbps"));
                    return;
                }
                options.bitrateKbps = static_cast<int>(v.asInt());
            } else if (key == "maxLongEdge") {
                if (!v.isInt() || v.asInt() < 2 || v.asInt() > kMaxLongEdge) {
                    SendError(id, "protocol/invalid_params",
                              "options.maxLongEdge must be an integer 2..1920",
                              DetailsField("options.maxLongEdge"));
                    return;
                }
                options.maxLongEdge = static_cast<int>(v.asInt());
            } else if (key == "scalePercent") {
                if (!v.isInt() || !media::IsValidScalePercent(static_cast<int>(v.asInt()))) {
                    SendError(id, "protocol/invalid_params",
                              "options.scalePercent must be an integer 10..100 on the 5-percent step grid",
                              DetailsField("options.scalePercent"));
                    return;
                }
                options.scalePercent = static_cast<int>(v.asInt());
            } else if (key == "maxFps") {
                if (!v.isInt() || !media::IsValidMaxFps(static_cast<int>(v.asInt()))) {
                    SendError(id, "protocol/invalid_params",
                              "options.maxFps must be an integer 1..30",
                              DetailsField("options.maxFps"));
                    return;
                }
                options.maxFps = static_cast<int>(v.asInt());
            } else if (key == "imageTap") {
                if (!v.isBool()) {
                    SendError(id, "protocol/invalid_params", "options.imageTap must be a boolean",
                              DetailsField("options.imageTap"));
                    return;
                }
                options.imageTap = v.asBool();
            } else if (key == "bufferMinFps") {
                if (!v.isInt() || v.asInt() < media::kBufferMinFpsMin ||
                    v.asInt() > media::kBufferMinFpsMax) {
                    SendError(id, "protocol/invalid_params",
                              "options.bufferMinFps must be an integer 1..30",
                              DetailsField("options.bufferMinFps"));
                    return;
                }
                options.bufferMinFps = static_cast<int>(v.asInt());
            } else if (key == "imageTapQuality") {
                if (!v.isInt() || v.asInt() < media::kImageTapMinQuality ||
                    v.asInt() > media::kImageTapMaxQuality) {
                    SendError(id, "protocol/invalid_params",
                              "options.imageTapQuality must be an integer 1..100",
                              DetailsField("options.imageTapQuality"));
                    return;
                }
                options.imageTapQuality = static_cast<int>(v.asInt());
            } else if (key == "imageTapMaxBytes") {
                if (!v.isInt() || v.asInt() < static_cast<int64_t>(media::kImageTapMinMaxBytes) ||
                    static_cast<size_t>(v.asInt()) > media::kImageTapMaxMaxBytes) {
                    SendError(id, "protocol/invalid_params",
                              "options.imageTapMaxBytes is outside the supported range",
                              DetailsField("options.imageTapMaxBytes"));
                    return;
                }
                options.imageTapMaxBytes = static_cast<int>(v.asInt());
            } else {
                SendError(id, "protocol/invalid_params", "unknown capture.start option",
                          DetailsField("options." + key));
                return;
            }
        }
    }
    if (options.imageTap && options.bufferMinFps > options.maxFps) {
        SendError(id, "protocol/invalid_params", "options.bufferMinFps must not exceed maxFps",
                  DetailsField("options.bufferMinFps"));
        return;
    }

    if (session_ && hasActiveSession_ && session_->IsStreaming()) {
        // Already streaming: return the current state without restarting.
        SendResponse(id, lastStartResult_);
        return;
    }
    if (session_) {
        session_->Stop();
        session_.reset();
        hasActiveSession_ = false;
    }

    auto session = std::make_unique<media::MediaSession>(media::SessionCallbacks{
        [this](const media::EncodedSample& sample) { return SendMediaSample(sample); },
        [this](const ipc::ImageHeader& header, const std::vector<uint8_t>& jpeg) {
            return SendImageFrame(header, jpeg);
        },
        [this]() { OnMediaPipeFailed(); },
        [this](const std::string& reason, const std::string& message) {
            OnCaptureInterrupted(reason, message);
        },
    });

    media::StartResult startResult;
    std::string errReason;
    std::string errMessage;
    if (!session->Start(options, startResult, errReason, errMessage)) {
        Value details = DetailsReason(errReason);
        details.Set("message", Value::MakeString(errMessage));
        SendError(id, "media/unavailable", "capture start failed", details);
        session.reset();
        return;
    }
    lastStartResult_ = BuildStartResult(startResult);
    session_ = std::move(session);
    hasActiveSession_ = true;
    SendResponse(id, lastStartResult_);
}

void ControlServer::HandleCaptureConfigure(uint64_t id, const json::Value& params) {
    std::string badKey;
    if (!CheckAllowedKeys(params,
                          {"scalePercent", "maxFps", "bitrateKbps", "requestKeyframe",
                           "bufferMinFps"},
                          badKey)) {
        SendError(id, "protocol/invalid_params", "unknown capture.configure parameter",
                  DetailsField(badKey));
        return;
    }
    media::ConfigureOptions options;
    if (const Value* v = params.Find("scalePercent")) {
        if (!v->isInt() || !media::IsValidScalePercent(static_cast<int>(v->asInt()))) {
            SendError(id, "protocol/invalid_params",
                      "scalePercent must be an integer 10..100 on the 5-percent step grid",
                      DetailsField("scalePercent"));
            return;
        }
        options.hasScalePercent = true;
        options.scalePercent = static_cast<int>(v->asInt());
    }
    if (const Value* v = params.Find("maxFps")) {
        if (!v->isInt() || !media::IsValidMaxFps(static_cast<int>(v->asInt()))) {
            SendError(id, "protocol/invalid_params", "maxFps must be an integer 1..30",
                      DetailsField("maxFps"));
            return;
        }
        options.hasMaxFps = true;
        options.maxFps = static_cast<int>(v->asInt());
    }
    if (const Value* v = params.Find("bitrateKbps")) {
        if (!v->isInt() || v->asInt() < kBitrateKbpsMin || v->asInt() > kBitrateKbpsMax) {
            SendError(id, "protocol/invalid_params",
                      "bitrateKbps must be an integer 4000..6000",
                      DetailsField("bitrateKbps"));
            return;
        }
        options.hasBitrateKbps = true;
        options.bitrateKbps = static_cast<int>(v->asInt());
    }
    if (const Value* v = params.Find("requestKeyframe")) {
        if (!v->isBool()) {
            SendError(id, "protocol/invalid_params", "requestKeyframe must be a boolean",
                      DetailsField("requestKeyframe"));
            return;
        }
        options.requestKeyframe = v->asBool();
    }
    if (const Value* v = params.Find("bufferMinFps")) {
        if (!v->isInt() || v->asInt() < media::kBufferMinFpsMin ||
            v->asInt() > media::kBufferMinFpsMax) {
            SendError(id, "protocol/invalid_params", "bufferMinFps must be an integer 1..30",
                      DetailsField("bufferMinFps"));
            return;
        }
        options.hasBufferMinFps = true;
        options.bufferMinFps = static_cast<int>(v->asInt());
    }
    if (!session_ || !hasActiveSession_) {
        SendError(id, "media/unavailable", "capture session is not active",
                  DetailsReason("no_active_session"));
        return;
    }
    if (!session_->IsStreaming()) {
        SendError(id, "media/unavailable", "capture is not streaming",
                  DetailsReason("capture_not_streaming"));
        return;
    }

    media::ConfigureResult configureResult;
    std::string errReason;
    std::string errMessage;
    if (!session_->Configure(options, configureResult, errReason, errMessage)) {
        Value details = DetailsReason(errReason);
        details.Set("message", Value::MakeString(errMessage));
        SendError(id, "media/unavailable", "capture configure failed", details);
        return;
    }

    const char* state = configureResult.requiresRestart ? "requires_restart" : "configured";
    Value result = BuildStatusResult(configureResult.status, state);
    result.Set("state", Value::MakeString(state));
    result.Set("appliedToCapture", Value::MakeBool(configureResult.applied));
    result.Set("requiresRestart", Value::MakeBool(configureResult.requiresRestart));
    result.Set("maxFpsApplied", Value::MakeBool(configureResult.maxFpsApplied));
    result.Set("bitrateKbpsApplied", Value::MakeBool(configureResult.bitrateKbpsApplied));
    if (configureResult.pendingScalePercent > 0) {
        result.Set("pendingScalePercent", Value::MakeInt(configureResult.pendingScalePercent));
    }
    if (configureResult.pendingMaxFps > 0) {
        result.Set("pendingMaxFps", Value::MakeInt(configureResult.pendingMaxFps));
    }
    if (configureResult.pendingBitrateKbps > 0) {
        result.Set("pendingBitrateKbps", Value::MakeInt(configureResult.pendingBitrateKbps));
    }
    Value limitations = Value::MakeArray();
    if (configureResult.requiresRestart) {
        limitations.Push(Value::MakeString("scale_change_requires_capture_restart"));
    }
    result.Set("limitations", limitations);
    SendResponse(id, result);
}

void ControlServer::HandleCaptureStop(uint64_t id, const json::Value& params) {
    std::string badKey;
    if (!CheckEmptyParams(params, badKey)) {
        SendError(id, "protocol/invalid_params", "capture.stop takes no parameters",
                  DetailsField(badKey));
        return;
    }
    if (session_) {
        session_->Stop();
        session_.reset();
    }
    hasActiveSession_ = false;
    Value result = Value::MakeObject();
    result.Set("state", Value::MakeString("stopped"));
    SendResponse(id, result);
}

void ControlServer::HandleMediaFeedback(uint64_t id, const json::Value& params) {
    std::string badKey;
    if (!CheckAllowedKeys(params, {"targetBitrateKbps", "fps", "requestKeyframe"}, badKey)) {
        SendError(id, "protocol/invalid_params", "unknown media.feedback parameter",
                  DetailsField(badKey));
        return;
    }
    int targetBitrate = 0;
    int fps = 0;
    bool requestKeyframe = false;
    if (const Value* v = params.Find("targetBitrateKbps")) {
        if (!v->isInt() || v->asInt() < kBitrateKbpsMin || v->asInt() > kBitrateKbpsMax) {
            SendError(id, "protocol/invalid_params",
                      "targetBitrateKbps must be an integer 4000..6000",
                      DetailsField("targetBitrateKbps"));
            return;
        }
        targetBitrate = static_cast<int>(v->asInt());
    }
    if (const Value* v = params.Find("fps")) {
        if (!v->isInt() || v->asInt() < 1 || v->asInt() > kFpsMax) {
            SendError(id, "protocol/invalid_params", "fps must be an integer 1..30",
                      DetailsField("fps"));
            return;
        }
        fps = static_cast<int>(v->asInt());
    }
    if (const Value* v = params.Find("requestKeyframe")) {
        if (!v->isBool()) {
            SendError(id, "protocol/invalid_params", "requestKeyframe must be a boolean",
                      DetailsField("requestKeyframe"));
            return;
        }
        requestKeyframe = v->asBool();
    }
    Value result = Value::MakeObject();
    result.Set("accepted", Value::MakeBool(true));
    if (session_ && hasActiveSession_) {
        const media::SessionStatus status = session_->Feedback(targetBitrate, fps, requestKeyframe);
        Value statusResult = BuildStatusResult(status, status.streaming ? "streaming" : "stopped");
        for (const auto& member : statusResult.members()) {
            result.Set(member.first, member.second);
        }
    } else {
        result.Set("state", Value::MakeString("stopped"));
    }
    SendResponse(id, result);
}

bool ControlServer::SendMediaSample(const media::EncodedSample& sample) {
    if (shuttingDown_.load()) return true;
    ipc::SampleHeader header;
    header.frameSeq = sample.frameSeq;
    header.ptsUs = sample.ptsUs;
    header.captureStartUs = sample.captureStartUs;
    header.encodeDoneUs = sample.encodeDoneUs;
    header.width = sample.width;
    header.height = sample.height;
    header.isKeyframe = sample.keyframe;
    header.sizeBytes = static_cast<uint32_t>(
        std::min<size_t>(sample.annexB.size(), ipc::kMaxMediaPayload));
    header.droppedFrames = sample.droppedFrames;

    std::vector<uint8_t> payload;
    if (!ipc::BuildMediaPayload(header, sample.annexB.data(), sample.annexB.size(), payload)) {
        // Sample larger than the protocol media limit: skip it (drop, not a pipe failure).
        return true;
    }
    std::lock_guard<std::mutex> lock(mediaWriteMutex_);
    const uint64_t seq = mediaSendSeq_.fetch_add(1) + 1;
    std::string err;
    if (!media_.WriteFrame(ipc::kFrameTypeMedia, 0, seq, payload.data(), payload.size(), err)) {
        OnMediaPipeFailed();
        return false;
    }
    return true;
}

bool ControlServer::SendImageFrame(const ipc::ImageHeader& header,
                                   const std::vector<uint8_t>& jpeg) {
    if (shuttingDown_.load()) return true;
    if (jpeg.empty()) return true;
    if (jpeg.size() > ipc::kMaxImagePayload - ipc::kImageHeaderSize) return true;
    std::vector<uint8_t> payload;
    if (!ipc::BuildImagePayload(header, jpeg.data(), jpeg.size(), payload)) return true;
    std::lock_guard<std::mutex> lock(mediaWriteMutex_);
    const uint64_t seq = mediaSendSeq_.fetch_add(1) + 1;
    std::string err;
    if (!media_.WriteFrame(ipc::kFrameTypeImage, 0, seq, payload.data(), payload.size(), err)) {
        OnMediaPipeFailed();
        return false;
    }
    return true;
}

void ControlServer::OnMediaPipeFailed() {
    if (shuttingDown_.load()) return;
    if (mediaFailed_.exchange(true)) return;
    shutdownRequested_.store(true);
    if (controlThreadHandle_ != nullptr) {
        CancelSynchronousIo(static_cast<HANDLE>(controlThreadHandle_));
    }
    control_.Close();
}

void ControlServer::OnCaptureInterrupted(const std::string& reason, const std::string& message) {
    if (shuttingDown_.load()) return;
    Value params = Value::MakeObject();
    params.Set("ocuCode", Value::MakeString("media/capture_lost"));
    params.Set("message", Value::MakeString(message));
    params.Set("reason", Value::MakeString(reason));
    SendNotification("capture.interrupted", params);
    // The MediaSession already stopped its capture/encode threads; capture.stop
    // or a subsequent capture.start will join/release them on the main thread.
}

int ControlServer::Run() {
    HANDLE dup = nullptr;
    if (DuplicateHandle(GetCurrentProcess(), GetCurrentThread(), GetCurrentProcess(), &dup, 0,
                        FALSE, DUPLICATE_SAME_ACCESS)) {
        controlThreadHandle_ = dup;
    }

    int exitCode = 0;
    uint64_t lastRecvSeq = 0;

    for (;;) {
        if (shutdownRequested_.load()) {
            exitCode = 1;
            break;
        }
        FrameHeader hdr;
        std::vector<uint8_t> payload;
        FrameReadError readErr;
        const ReadStatus status = control_.ReadFrame(hdr, payload, readErr);
        if (shutdownRequested_.load()) {
            exitCode = 1;
            break;
        }
        if (status == ReadStatus::Eof) {
            exitCode = 0;
            break;
        }
        if (status == ReadStatus::Error) {
            // No valid request id is available, and helperipc rejects id=0
            // responses, so close the pipe instead of emitting an invalid frame.
            exitCode = 1;
            break;
        }
        if (hdr.type != ipc::kFrameTypeControl) {
            exitCode = 1;
            break;
        }
        if ((lastRecvSeq == 0 && hdr.seq != 1) || (lastRecvSeq != 0 && hdr.seq <= lastRecvSeq)) {
            exitCode = 1;
            break;
        }
        lastRecvSeq = hdr.seq;

        const std::string text(reinterpret_cast<const char*>(payload.data()), payload.size());
        Value msg;
        std::string jsonErr;
        if (!json::ParseStrict(text, msg, jsonErr) || !msg.isObject()) {
            exitCode = 1;
            break;
        }

        const Value* idValue = msg.Find("id");
        const bool idValid = idValue != nullptr && idValue->isInt() && idValue->asInt() > 0;
        const uint64_t id = idValid ? static_cast<uint64_t>(idValue->asInt()) : 0;
        const bool wasHello = helloDone_.load();

        std::string badKey;
        if (!CheckAllowedKeys(msg, {"id", "method", "params"}, badKey)) {
            SendError(id, "protocol/invalid_params", "unknown request field", DetailsField(badKey));
            if (!wasHello) {
                exitCode = 1;
                break;
            }
            continue;
        }
        const Value* methodValue = msg.Find("method");
        const Value* paramsValue = msg.Find("params");
        if (!idValid || methodValue == nullptr || !methodValue->isString() ||
            paramsValue == nullptr || !paramsValue->isObject()) {
            SendError(id, "protocol/invalid_params",
                      "request must be {\"id\":<u64>,\"method\":<string>,\"params\":{...}}",
                      Value::MakeObject());
            if (!wasHello) {
                exitCode = 1;
                break;
            }
            continue;
        }
        const std::string& method = methodValue->asString();
        const Value& params = *paramsValue;

        if (!wasHello) {
            if (method != "hello") {
                SendError(id, "helper/unavailable",
                          "first control message must be hello", DetailsReason("hello_required"));
                exitCode = 1;
                break;
            }
            bool fatal = true;
            const bool ok = HandleHello(id, params, fatal);
            if (!ok) {
                exitCode = 1;
                break;
            }
            continue;
        }

        if (method == "hello") {
            SendError(id, "protocol/invalid_params", "hello was already completed",
                      DetailsReason("already_initialized"));
            continue;
        }
        if (method == "capabilities.get") {
            if (!CheckEmptyParams(params, badKey)) {
                SendError(id, "protocol/invalid_params", "capabilities.get takes no parameters",
                          DetailsField(badKey));
                continue;
            }
            Value result = Value::MakeObject();
            result.Set("capabilities", BuildCapabilities());
            SendResponse(id, result);
            continue;
        }
        if (method == "health.ping") {
            if (!CheckAllowedKeys(params, {"nonce"}, badKey)) {
                SendError(id, "protocol/invalid_params", "unknown health.ping parameter",
                          DetailsField(badKey));
                continue;
            }
            const Value* nonce = params.Find("nonce");
            if (nonce == nullptr) {
                SendError(id, "protocol/invalid_params", "nonce is required",
                          DetailsField("nonce"));
                continue;
            }
            Value result = Value::MakeObject();
            result.Set("nonce", *nonce);
            SendResponse(id, result);
            continue;
        }
        if (method == "capture.start") {
            HandleCaptureStart(id, params);
            continue;
        }
        if (method == "capture.stop") {
            HandleCaptureStop(id, params);
            continue;
        }
        if (method == "capture.configure") {
            HandleCaptureConfigure(id, params);
            continue;
        }
        if (method == "media.feedback") {
            HandleMediaFeedback(id, params);
            continue;
        }
        if (method == "shutdown") {
            if (!CheckEmptyParams(params, badKey)) {
                SendError(id, "protocol/invalid_params", "shutdown takes no parameters",
                          DetailsField(badKey));
                continue;
            }
            Value result = Value::MakeObject();
            result.Set("ok", Value::MakeBool(true));
            SendResponse(id, result);
            exitCode = 0;
            break;
        }
        {
            Value details = Value::MakeObject();
            details.Set("method", Value::MakeString(method));
            SendError(id, "helper/unsupported_command", "unsupported method: " + method, details);
        }
    }

    shuttingDown_.store(true);
    if (session_) {
        session_->Stop();
        session_.reset();
    }
    hasActiveSession_ = false;
    return exitCode;
}

}  // namespace ocu
