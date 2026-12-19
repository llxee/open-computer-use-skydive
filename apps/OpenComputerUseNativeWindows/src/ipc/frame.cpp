#include "ipc/frame.h"

#include <cstring>

namespace ocu::ipc {

uint16_t ReadU16LE(const uint8_t* p) {
    return static_cast<uint16_t>(p[0]) | (static_cast<uint16_t>(p[1]) << 8);
}

uint32_t ReadU32LE(const uint8_t* p) {
    return static_cast<uint32_t>(p[0]) |
           (static_cast<uint32_t>(p[1]) << 8) |
           (static_cast<uint32_t>(p[2]) << 16) |
           (static_cast<uint32_t>(p[3]) << 24);
}

uint64_t ReadU64LE(const uint8_t* p) {
    uint64_t v = 0;
    for (int i = 7; i >= 0; --i) {
        v = (v << 8) | static_cast<uint64_t>(p[i]);
    }
    return v;
}

void WriteU16LE(uint8_t* p, uint16_t v) {
    p[0] = static_cast<uint8_t>(v & 0xFF);
    p[1] = static_cast<uint8_t>((v >> 8) & 0xFF);
}

void WriteU32LE(uint8_t* p, uint32_t v) {
    p[0] = static_cast<uint8_t>(v & 0xFF);
    p[1] = static_cast<uint8_t>((v >> 8) & 0xFF);
    p[2] = static_cast<uint8_t>((v >> 16) & 0xFF);
    p[3] = static_cast<uint8_t>((v >> 24) & 0xFF);
}

void WriteU64LE(uint8_t* p, uint64_t v) {
    for (int i = 0; i < 8; ++i) {
        p[i] = static_cast<uint8_t>((v >> (8 * i)) & 0xFF);
    }
}

std::vector<uint8_t> EncodeFrame(uint16_t type, uint16_t flags, uint64_t seq,
                                 const uint8_t* payload, size_t len) {
    std::vector<uint8_t> out(kFrameHeaderSize + len);
    out[0] = 'O';
    out[1] = 'C';
    out[2] = 'U';
    out[3] = 'H';
    WriteU16LE(out.data() + 4, kFrameVersion);
    WriteU16LE(out.data() + 6, type);
    WriteU16LE(out.data() + 8, flags);
    WriteU64LE(out.data() + 10, seq);
    WriteU32LE(out.data() + 18, static_cast<uint32_t>(len));
    if (len > 0 && payload != nullptr) {
        std::memcpy(out.data() + kFrameHeaderSize, payload, len);
    }
    return out;
}

bool DecodeFrameHeader(const uint8_t* header, FrameHeader& out, std::string& ocuCode, std::string& message) {
    if (header[0] != 'O' || header[1] != 'C' || header[2] != 'U' || header[3] != 'H') {
        ocuCode = "helper/protocol_error";
        message = "invalid frame magic";
        return false;
    }
    out.version = ReadU16LE(header + 4);
    out.type = ReadU16LE(header + 6);
    out.flags = ReadU16LE(header + 8);
    out.seq = ReadU64LE(header + 10);
    out.len = ReadU32LE(header + 18);

    if (out.version != kFrameVersion) {
        ocuCode = "helper/protocol_error";
        message = "unsupported frame version";
        return false;
    }
    if (out.type != kFrameTypeControl && out.type != kFrameTypeMedia &&
        out.type != kFrameTypeImage) {
        ocuCode = "helper/protocol_error";
        message = "unknown frame type";
        return false;
    }
    if (out.flags != 0) {
        ocuCode = "helper/protocol_error";
        message = "unsupported frame flags";
        return false;
    }
    if (out.type == kFrameTypeControl) {
        if (out.len > kMaxControlPayload) {
            ocuCode = "protocol/message_too_large";
            message = "control payload exceeds 1 MiB limit";
            return false;
        }
    } else if (out.type == kFrameTypeMedia) {
        if (out.len > kMaxMediaPayload) {
            ocuCode = "protocol/message_too_large";
            message = "media payload exceeds 8 MiB limit";
            return false;
        }
        if (out.len < kSampleHeaderSize) {
            ocuCode = "helper/protocol_error";
            message = "media payload smaller than sample header";
            return false;
        }
    } else {
        if (out.len > kMaxImagePayload) {
            ocuCode = "protocol/message_too_large";
            message = "image payload exceeds 1 MiB limit";
            return false;
        }
        if (out.len < kImageHeaderSize) {
            ocuCode = "helper/protocol_error";
            message = "image payload smaller than image header";
            return false;
        }
    }
    return true;
}

void EncodeSampleHeader(const SampleHeader& h, uint8_t out[kSampleHeaderSize]) {
    WriteU64LE(out + 0, h.frameSeq);
    WriteU64LE(out + 8, h.ptsUs);
    WriteU64LE(out + 16, h.captureStartUs);
    WriteU64LE(out + 24, h.encodeDoneUs);
    WriteU32LE(out + 32, h.width);
    WriteU32LE(out + 36, h.height);
    out[40] = h.isKeyframe ? 1 : 0;
    uint16_t flags = h.flags;
    if (h.isKeyframe) {
        flags |= kSampleFlagKeyframe;
    } else {
        flags &= static_cast<uint16_t>(~kSampleFlagKeyframe);
    }
    out[41] = static_cast<uint8_t>(flags);
    WriteU16LE(out + 42, 0);
    WriteU32LE(out + 44, h.sizeBytes);
    WriteU64LE(out + 48, h.droppedFrames);
}

bool BuildMediaPayload(const SampleHeader& header, const uint8_t* au, size_t auSize,
                       std::vector<uint8_t>& outPayload) {
    if (auSize > kMaxMediaPayload - kSampleHeaderSize) return false;
    if (auSize > 0xFFFFFFFFu) return false;
    outPayload.resize(kSampleHeaderSize + auSize);
    SampleHeader h = header;
    h.sizeBytes = static_cast<uint32_t>(auSize);
    if (h.isKeyframe) {
        h.flags |= kSampleFlagKeyframe;
    } else {
        h.flags &= static_cast<uint16_t>(~kSampleFlagKeyframe);
    }
    EncodeSampleHeader(h, outPayload.data());
    if (auSize > 0 && au != nullptr) {
        std::memcpy(outPayload.data() + kSampleHeaderSize, au, auSize);
    }
    return true;
}

void EncodeImageHeader(const ImageHeader& h, uint8_t out[kImageHeaderSize]) {
    WriteU64LE(out + 0, h.frameId);
    WriteU64LE(out + 8, h.ptsUs);
    WriteU64LE(out + 16, h.capturedAtUs);
    WriteU64LE(out + 24, h.geometryRevision);
    WriteU32LE(out + 32, h.sourceWidth);
    WriteU32LE(out + 36, h.sourceHeight);
    WriteU32LE(out + 40, h.imageWidth);
    WriteU32LE(out + 44, h.imageHeight);
    WriteU32LE(out + 48, static_cast<uint32_t>(h.monitorLeft));
    WriteU32LE(out + 52, static_cast<uint32_t>(h.monitorTop));
    WriteU32LE(out + 56, static_cast<uint32_t>(h.monitorRight));
    WriteU32LE(out + 60, static_cast<uint32_t>(h.monitorBottom));
    WriteU32LE(out + 64, h.dpi);
    WriteU16LE(out + 68, h.scalePercent);
    out[70] = h.format;
    out[71] = h.quality;
    WriteU32LE(out + 72, h.droppedImages);
    WriteU32LE(out + 76, h.payloadBytes);
    WriteU32LE(out + 80, h.flags);
    WriteU32LE(out + 84, 0);
}

bool BuildImagePayload(const ImageHeader& header, const uint8_t* jpeg, size_t jpegSize,
                       std::vector<uint8_t>& outPayload) {
    if (jpegSize == 0 || jpeg == nullptr) return false;
    if (jpegSize > kMaxImagePayload - kImageHeaderSize) return false;
    if (jpegSize > 0xFFFFFFFFu) return false;
    outPayload.resize(kImageHeaderSize + jpegSize);
    ImageHeader h = header;
    h.payloadBytes = static_cast<uint32_t>(jpegSize);
    EncodeImageHeader(h, outPayload.data());
    std::memcpy(outPayload.data() + kImageHeaderSize, jpeg, jpegSize);
    return true;
}

}  // namespace ocu::ipc
