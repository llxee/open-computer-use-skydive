// Pure synthetic unit tests (no desktop/WGC/MF usage) for framing, JSON and
// sample queue/color conversion logic.
#include <chrono>
#include <condition_variable>
#include <cstdio>
#include <cstring>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

#include "ipc/frame.h"
#include "ipc/json.h"
#include "media/convert.h"
#include "media/image_tap.h"
#include "media/sample_queue.h"

namespace {

int gFailures = 0;
int gChecks = 0;

#define CHECK(cond)                                                              \
    do {                                                                         \
        ++gChecks;                                                               \
        if (!(cond)) {                                                           \
            ++gFailures;                                                         \
            std::fprintf(stderr, "FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond); \
        }                                                                        \
    } while (0)

void TestFrameHeaderGolden() {
    using namespace ocu::ipc;
    const uint8_t payload[3] = {'{', '}', 0};
    const std::vector<uint8_t> frame =
        EncodeFrame(kFrameTypeControl, 0, 0x0102030405060708ULL, payload, 2);
    CHECK(frame.size() == kFrameHeaderSize + 2);
    CHECK(frame[0] == 'O' && frame[1] == 'C' && frame[2] == 'U' && frame[3] == 'H');
    CHECK(frame[4] == 1 && frame[5] == 0);     // version u16 LE = 1
    CHECK(frame[6] == 1 && frame[7] == 0);     // type u16 LE = 1
    CHECK(frame[8] == 0 && frame[9] == 0);     // flags u16 LE = 0
    CHECK(frame[10] == 0x08 && frame[17] == 0x01);  // seq u64 LE
    CHECK(frame[18] == 2 && frame[19] == 0 && frame[20] == 0 && frame[21] == 0);  // len u32 LE
    CHECK(frame[22] == '{' && frame[23] == '}');

    FrameHeader hdr{};
    std::string code, msg;
    CHECK(DecodeFrameHeader(frame.data(), hdr, code, msg));
    CHECK(hdr.version == 1 && hdr.type == kFrameTypeControl && hdr.flags == 0);
    CHECK(hdr.seq == 0x0102030405060708ULL && hdr.len == 2);

    // Corruption cases.
    std::vector<uint8_t> bad = frame;
    bad[0] = 'X';
    CHECK(!DecodeFrameHeader(bad.data(), hdr, code, msg));
    CHECK(code == "helper/protocol_error");

    bad = frame;
    bad[4] = 2;
    CHECK(!DecodeFrameHeader(bad.data(), hdr, code, msg));

    bad = frame;
    bad[6] = 9;
    CHECK(!DecodeFrameHeader(bad.data(), hdr, code, msg));

    bad = frame;
    bad[8] = 1;
    CHECK(!DecodeFrameHeader(bad.data(), hdr, code, msg));

    // Oversized control payload rejected with message_too_large.
    std::vector<uint8_t> oversize(kFrameHeaderSize, 0);
    std::memcpy(oversize.data(), "OCUH", 4);
    ocu::ipc::WriteU16LE(oversize.data() + 4, 1);
    ocu::ipc::WriteU16LE(oversize.data() + 6, 1);
    ocu::ipc::WriteU32LE(oversize.data() + 18, static_cast<uint32_t>(kMaxControlPayload + 1));
    CHECK(!DecodeFrameHeader(oversize.data(), hdr, code, msg));
    CHECK(code == "protocol/message_too_large");

    // Media frame smaller than sample header rejected.
    std::vector<uint8_t> tinyMedia(kFrameHeaderSize, 0);
    std::memcpy(tinyMedia.data(), "OCUH", 4);
    ocu::ipc::WriteU16LE(tinyMedia.data() + 4, 1);
    ocu::ipc::WriteU16LE(tinyMedia.data() + 6, kFrameTypeMedia);
    ocu::ipc::WriteU32LE(tinyMedia.data() + 18, 10);
    CHECK(!DecodeFrameHeader(tinyMedia.data(), hdr, code, msg));
}

void TestSampleHeaderGolden() {
    using namespace ocu::ipc;
    SampleHeader h;
    h.frameSeq = 0x1122334455667788ULL;
    h.ptsUs = 33333;
    h.captureStartUs = 1000;
    h.encodeDoneUs = 2000;
    h.width = 1920;
    h.height = 1080;
    h.isKeyframe = true;
    h.sizeBytes = 4;
    h.droppedFrames = 7;
    uint8_t raw[kSampleHeaderSize] = {};
    EncodeSampleHeader(h, raw);
    CHECK(raw[0] == 0x88 && raw[7] == 0x11);
    CHECK(ReadU64LE(raw + 8) == 33333);
    CHECK(ReadU64LE(raw + 16) == 1000);
    CHECK(ReadU64LE(raw + 24) == 2000);
    CHECK(ReadU32LE(raw + 32) == 1920);
    CHECK(ReadU32LE(raw + 36) == 1080);
    CHECK(raw[40] == 1);
    CHECK((raw[41] & 0x01) == 0x01);
    CHECK(raw[42] == 0 && raw[43] == 0);
    CHECK(ReadU32LE(raw + 44) == 4);
    CHECK(ReadU64LE(raw + 48) == 7);

    const uint8_t au[4] = {0, 0, 0, 1};
    std::vector<uint8_t> payload;
    h.sizeBytes = 0;
    CHECK(BuildMediaPayload(h, au, sizeof(au), payload));
    CHECK(payload.size() == kSampleHeaderSize + 4);
    CHECK(ReadU32LE(payload.data() + 44) == 4);
    CHECK(payload[56] == 0 && payload[59] == 1);
    CHECK(ReadU32LE(payload.data() + 44) + kSampleHeaderSize == payload.size());

    h.isKeyframe = false;
    h.flags = 0;
    CHECK(BuildMediaPayload(h, au, sizeof(au), payload));
    CHECK(payload[40] == 0 && (payload[41] & 0x01) == 0);

    // Too large AU rejected.
    std::vector<uint8_t> huge(kMaxMediaPayload, 0);
    CHECK(!BuildMediaPayload(h, huge.data(), huge.size(), payload));
}

void TestJsonStrict() {
    using namespace ocu::json;
    Value v;
    std::string err;
    CHECK(ParseStrict(R"({"id":7,"method":"health.ping","params":{"nonce":42}})", v, err));
    CHECK(v.isObject());
    CHECK(v.Find("method") != nullptr && v.Find("method")->asString() == "health.ping");
    CHECK(v.Find("id")->asInt() == 7);
    CHECK(Dump(v) == R"({"id":7,"method":"health.ping","params":{"nonce":42}})");

    // Unicode escape + UTF-8 string.
    CHECK(ParseStrict(R"({"s":"\u00e9\u4f60\ud83d\ude00\n"})", v, err));
    CHECK(v.Find("s") != nullptr && v.Find("s")->asString() == "\xC3\xA9\xE4\xBD\xA0\xF0\x9F\x98\x80\n");

    const char* badInputs[] = {
        "{\"a\":1,\"a\":2}",              // duplicate key
        "{\"a\":1} trailing",             // trailing garbage
        "\xEF\xBB\xBF{}",                 // BOM
        "{\"a\":\"\\ud800\"}",            // lone high surrogate
        "{\"a\":\"\\udc00\"}",            // lone low surrogate
        "{\"a\":\"\x01\"}",               // unescaped control char
        "{\"a\":\"\xC0\xAF\"}",           // overlong UTF-8
        "{\"a\":\"\xED\xA0\x80\"}",       // UTF-8 encoded surrogate
        "{\"a\":1.5}",                    // non-integer number
        "{\"a\":1e3}",                    // exponent
        "{\"a\":9007199254740992}",       // > 2^53-1
        "{\"a\":01}",                     // leading zero
        "[1,2,",                          // truncated
        "",                               // empty
        "{\"a\":\"\\x\"}",                // invalid escape
    };
    for (const char* input : badInputs) {
        Value out;
        std::string e;
        CHECK(!ParseStrict(input, out, e));
    }

    // Escape round trip for serializer.
    Value obj = Value::MakeObject();
    obj.Set("k", Value::MakeString(std::string("a\"b\\c\n\x01", 7)));
    CHECK(Dump(obj) == "{\"k\":\"a\\\"b\\\\c\\n\\u0001\"}");
}

void TestSampleQueueClose() {
    using namespace ocu::media;
    SampleQueue q(2, 1024);
    q.Close();
    EncodedSample out;
    CHECK(!q.Pop(out));
    EncodedSample s;
    s.keyframe = false;
    s.annexB.assign(4, 0);
    CHECK(q.Push(std::move(s)) == PushResult::DroppedNonKey);
    q.Reset();
    CHECK(q.Depth() == 0);
}

void TestConvert() {
    using namespace ocu::media;
    PixelSize s1 = FitToMaxLongEdge(2560, 1440, 1920);
    CHECK(s1.width == 1920 && s1.height == 1080);
    PixelSize s2 = FitToMaxLongEdge(1366, 768, 1920);
    CHECK(s2.width == 1366 && s2.height == 768);
    PixelSize s3 = FitToMaxLongEdge(3840, 2160, 1920);
    CHECK(s3.width == 1920 && s3.height == 1080);
    PixelSize s4 = FitToMaxLongEdge(1000, 1001, 1920);
    CHECK((s4.width % 2) == 0 && (s4.height % 2) == 0);

    // H-1 cost controls: validation and linear scaling consistent with
    // rtmedia.ScaleDimensions / roundHalfToEven.
    CHECK(IsValidScalePercent(10) && IsValidScalePercent(50) && IsValidScalePercent(100));
    CHECK(!IsValidScalePercent(0) && !IsValidScalePercent(105) && !IsValidScalePercent(12) &&
          !IsValidScalePercent(101));
    CHECK(IsValidMaxFps(1) && IsValidMaxFps(30));
    CHECK(!IsValidMaxFps(0) && !IsValidMaxFps(31));
    PixelSize scaled1 = ComputeOutputSize(1920, 1200, 50, 1920);
    CHECK(scaled1.width == 960 && scaled1.height == 600);
    PixelSize scaled2 = ComputeOutputSize(1366, 768, 50, 1920);
    CHECK(scaled2.width == 684 && scaled2.height == 384);
    PixelSize scaled3 = ComputeOutputSize(102, 102, 50, 1920);
    CHECK(scaled3.width == 52 && scaled3.height == 52);
    PixelSize scaled4 = ComputeOutputSize(1920, 1200, 100, 1920);
    CHECK(scaled4.width == 1920 && scaled4.height == 1200);
    PixelSize scaled5 = ComputeOutputSize(2560, 1440, 100, 1920);
    CHECK(scaled5.width == 1920 && scaled5.height == 1080);
    PixelSize scaled6 = ComputeOutputSize(3840, 2160, 50, 1920);
    CHECK(scaled6.width == 1920 && scaled6.height == 1080);

    // 2x2 solid red BGRA -> NV12 (BT.709 limited range).
    const uint8_t bgra[2 * 2 * 4] = {
        0, 0, 255, 255, 0, 0, 255, 255,
        0, 0, 255, 255, 0, 0, 255, 255,
    };
    uint8_t nv12[2 * 2 * 3 / 2] = {};
    BgraToNv12(bgra, 2 * 4, 2, 2, nv12, 2, 2);
    CHECK(nv12[0] >= 60 && nv12[0] <= 66);     // Y for red ~63
    CHECK(nv12[1] >= 60 && nv12[1] <= 66);
    CHECK(nv12[2] >= 60 && nv12[2] <= 66);
    CHECK(nv12[3] >= 60 && nv12[3] <= 66);
    CHECK(nv12[4] >= 98 && nv12[4] <= 106);    // U ~102
    CHECK(nv12[5] >= 235 && nv12[5] <= 245);   // V ~240

    // Downscale 4x2 -> 2x2 should not crash and produce valid buffer.
    std::vector<uint8_t> src(4 * 2 * 4, 0x80);
    std::vector<uint8_t> dst(2 * 2 * 3 / 2, 0);
    BgraToNv12(src.data(), 4 * 4, 4, 2, dst.data(), 2, 2);
    CHECK(dst[0] > 0);
}

void TestImageHeaderPayload() {
    using namespace ocu::ipc;
    ImageHeader h;
    h.frameId = 0x0102030405060708ULL;
    h.ptsUs = 111;
    h.capturedAtUs = 222;
    h.geometryRevision = 3;
    h.sourceWidth = 1920;
    h.sourceHeight = 1200;
    h.imageWidth = 960;
    h.imageHeight = 600;
    h.monitorLeft = -10;
    h.monitorTop = 20;
    h.monitorRight = 1910;
    h.monitorBottom = 1220;
    h.dpi = 120;
    h.scalePercent = 50;
    h.format = kImageFormatJPEG;
    h.quality = 85;
    h.droppedImages = 7;
    const uint8_t jpeg[4] = {0xFF, 0xD8, 0xFF, 0xD9};
    std::vector<uint8_t> payload;
    CHECK(BuildImagePayload(h, jpeg, sizeof(jpeg), payload));
    CHECK(payload.size() == kImageHeaderSize + 4);
    CHECK(ReadU64LE(payload.data() + 0) == h.frameId);
    CHECK(ReadU64LE(payload.data() + 8) == 111);
    CHECK(ReadU64LE(payload.data() + 16) == 222);
    CHECK(ReadU64LE(payload.data() + 24) == 3);
    CHECK(ReadU32LE(payload.data() + 32) == 1920);
    CHECK(ReadU32LE(payload.data() + 36) == 1200);
    CHECK(ReadU32LE(payload.data() + 40) == 960);
    CHECK(ReadU32LE(payload.data() + 44) == 600);
    CHECK(static_cast<int32_t>(ReadU32LE(payload.data() + 48)) == -10);
    CHECK(static_cast<int32_t>(ReadU32LE(payload.data() + 60)) == 1220);
    CHECK(ReadU32LE(payload.data() + 64) == 120);
    CHECK(ReadU16LE(payload.data() + 68) == 50);
    CHECK(payload[70] == kImageFormatJPEG && payload[71] == 85);
    CHECK(ReadU32LE(payload.data() + 72) == 7);
    CHECK(ReadU32LE(payload.data() + 76) == 4);
    CHECK(ReadU32LE(payload.data() + 80) == 0 && ReadU32LE(payload.data() + 84) == 0);
    CHECK(std::memcmp(payload.data() + kImageHeaderSize, jpeg, sizeof(jpeg)) == 0);

    CHECK(!BuildImagePayload(h, nullptr, 0, payload));
    std::vector<uint8_t> huge(kMaxImagePayload, 0);
    CHECK(!BuildImagePayload(h, huge.data(), huge.size(), payload));

    // Outer frame type validation for image frames.
    std::vector<uint8_t> framePayload;
    CHECK(BuildImagePayload(h, jpeg, sizeof(jpeg), framePayload));
    std::vector<uint8_t> frame = EncodeFrame(kFrameTypeImage, 0, 5, framePayload.data(),
                                             framePayload.size());
    FrameHeader hdr{};
    std::string code, msg;
    CHECK(DecodeFrameHeader(frame.data(), hdr, code, msg));
    CHECK(hdr.type == kFrameTypeImage && hdr.seq == 5 && hdr.len == framePayload.size());

    std::vector<uint8_t> tiny(kFrameHeaderSize, 0);
    std::memcpy(tiny.data(), "OCUH", 4);
    WriteU16LE(tiny.data() + 4, 1);
    WriteU16LE(tiny.data() + 6, kFrameTypeImage);
    WriteU32LE(tiny.data() + 18, static_cast<uint32_t>(kImageHeaderSize - 1));
    CHECK(!DecodeFrameHeader(tiny.data(), hdr, code, msg));

    std::vector<uint8_t> oversize(kFrameHeaderSize, 0);
    std::memcpy(oversize.data(), "OCUH", 4);
    WriteU16LE(oversize.data() + 4, 1);
    WriteU16LE(oversize.data() + 6, kFrameTypeImage);
    WriteU32LE(oversize.data() + 18, static_cast<uint32_t>(kMaxImagePayload + 1));
    CHECK(!DecodeFrameHeader(oversize.data(), hdr, code, msg));
    CHECK(code == "protocol/message_too_large");
}

void TestImageTapWicRateLimitAndEncode() {
    using namespace ocu::media;
    std::mutex mu;
    std::condition_variable cv;
    std::vector<ocu::ipc::ImageHeader> headers;
    std::vector<std::vector<uint8_t>> jpegs;

    ImageTapOptions options;
    options.sourceWidth = 64;
    options.sourceHeight = 64;
    options.imageWidth = 32;
    options.imageHeight = 32;
    options.scalePercent = 50;
    options.quality = 80;
    options.maxImageBytes = 65536;
    options.maxFps = 5;
    options.bufferMinFps = 5;
    options.geometryRevision = 3;
    options.monitorLeft = 0;
    options.monitorTop = 0;
    options.monitorRight = 64;
    options.monitorBottom = 64;
    options.dpi = 96;

    ImageTap tap(options, [&](const ocu::ipc::ImageHeader& header,
                              const std::vector<uint8_t>& jpeg) {
        std::lock_guard<std::mutex> lock(mu);
        headers.push_back(header);
        jpegs.push_back(jpeg);
        cv.notify_all();
        return true;
    });
    std::string errReason, errMessage;
    const bool started = tap.Start(errReason, errMessage);
    CHECK(started);
    if (!started) {
        std::fprintf(stderr, "ImageTap start failed: %s %s\n", errReason.c_str(),
                     errMessage.c_str());
        return;
    }

    std::vector<uint8_t> bgra(64 * 64 * 4);
    for (int y = 0; y < 64; ++y) {
        for (int x = 0; x < 64; ++x) {
            uint8_t* p = bgra.data() + (static_cast<size_t>(y) * 64 + x) * 4;
            p[0] = static_cast<uint8_t>(x * 4);
            p[1] = static_cast<uint8_t>(y * 4);
            p[2] = static_cast<uint8_t>((x + y) * 2);
            p[3] = 255;
        }
    }

    auto waitHeaders = [&](size_t want) {
        std::unique_lock<std::mutex> lock(mu);
        cv.wait_for(lock, std::chrono::milliseconds(1500), [&]() { return headers.size() >= want; });
    };

    tap.Submit(bgra.data(), 64 * 4, 1000, 1000);
    waitHeaders(1);
    {
        std::lock_guard<std::mutex> lock(mu);
        CHECK(headers.size() == 1);
        if (!headers.empty()) {
            const auto& h = headers[0];
            CHECK(h.frameId == 1);
            CHECK(h.sourceWidth == 64 && h.sourceHeight == 64);
            CHECK(h.imageWidth == 32 && h.imageHeight == 32);
            CHECK(h.scalePercent == 50 && h.quality == 80);
            CHECK(h.format == ocu::ipc::kImageFormatJPEG);
            CHECK(h.geometryRevision == 3);
            CHECK(h.dpi == 96);
            CHECK(h.droppedImages == 0);
            CHECK(!jpegs.empty() && jpegs[0].size() >= 4 && jpegs[0][0] == 0xFF &&
                  jpegs[0][1] == 0xD8);
            CHECK(jpegs[0].size() <= options.maxImageBytes);
        }
    }

    // 5 fps strict spacing = 200000us; 5000us arrival is dropped, no queueing.
    tap.Submit(bgra.data(), 64 * 4, 5000, 5000);
    std::this_thread::sleep_for(std::chrono::milliseconds(40));
    {
        std::lock_guard<std::mutex> lock(mu);
        CHECK(headers.size() == 1);
    }
    CHECK(tap.DroppedTotal() >= 1);

    tap.Submit(bgra.data(), 64 * 4, 300000, 300000);
    waitHeaders(2);
    {
        std::lock_guard<std::mutex> lock(mu);
        CHECK(headers.size() == 2);
        if (headers.size() >= 2) {
            CHECK(headers[1].frameId > headers[0].frameId);
            CHECK(headers[1].droppedImages >= 1);
            CHECK(jpegs[1].size() >= 4 && jpegs[1][0] == 0xFF && jpegs[1][1] == 0xD8);
        }
    }
    const uint64_t encoded = tap.EncodedTotal();
    CHECK(encoded >= 2);
    tap.Stop();
    tap.Stop();
}

}  // namespace

int main() {
    // Note: TestSampleQueue does not call Pop on an empty open queue (it would
    // block); the code path is replaced by TestSampleQueueClose below.
    TestFrameHeaderGolden();
    TestSampleHeaderGolden();
    TestJsonStrict();
    TestSampleQueueClose();
    TestConvert();
    TestImageHeaderPayload();
    TestImageTapWicRateLimitAndEncode();

    // Queue test adjusted locally to avoid blocking Pop on an open empty queue.
    {
        using namespace ocu::media;
        SampleQueue q(3, 1024 * 1024);
        auto make = [](uint64_t seq, bool key) {
            EncodedSample s;
            s.frameSeq = seq;
            s.keyframe = key;
            s.annexB.assign(16, static_cast<uint8_t>(seq));
            return s;
        };
        CHECK(q.Push(make(1, true)) == PushResult::Enqueued);
        CHECK(q.Push(make(2, false)) == PushResult::Enqueued);
        CHECK(q.Push(make(3, false)) == PushResult::Enqueued);
        CHECK(q.Push(make(4, false)) == PushResult::DroppedNonKey);
        CHECK(q.DroppedTotal() == 1);
        CHECK(q.Push(make(5, true)) == PushResult::Enqueued);
        CHECK(q.DroppedTotal() == 2);
        EncodedSample out;
        CHECK(q.Pop(out) && out.frameSeq == 1 && out.keyframe);
        CHECK(q.Pop(out) && out.frameSeq == 3 && !out.keyframe);
        CHECK(q.Pop(out) && out.frameSeq == 5 && out.keyframe);
        q.Close();
        CHECK(!q.Pop(out));
    }

    if (gFailures == 0) {
        std::printf("synthetic tests passed (%d checks)\n", gChecks);
        return 0;
    }
    std::fprintf(stderr, "synthetic tests failed: %d/%d checks failed\n", gFailures, gChecks);
    return 1;
}
