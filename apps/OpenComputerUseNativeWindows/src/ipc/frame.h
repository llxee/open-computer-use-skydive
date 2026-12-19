#pragma once

#include <cstddef>
#include <cstdint>
#include <string>
#include <vector>

namespace ocu::ipc {

// Outer binary frame header (little endian, 22 bytes):
//   0  magic[4] = "OCUH"
//   4  version u16 = 1
//   6  type    u16 (1 = control JSON, 2 = media sample)
//   8  flags   u16 = 0
//  10  seq     u64 (per direction, monotonic from 1)
//  18  len     u32 (payload bytes)
inline constexpr size_t kFrameHeaderSize = 22;
inline constexpr uint16_t kFrameVersion = 1;
inline constexpr uint16_t kFrameTypeControl = 1;
inline constexpr uint16_t kFrameTypeMedia = 2;
inline constexpr uint16_t kFrameTypeImage = 3;
inline constexpr size_t kMaxControlPayload = 1024 * 1024;       // 1 MiB
inline constexpr size_t kMaxMediaPayload = 8 * 1024 * 1024;     // 8 MiB
// Image tap frames (type 3) carry one fixed header plus a JPEG payload and
// share the strict 1 MiB cap with the Go helperipc client.
inline constexpr size_t kMaxImagePayload = 1024 * 1024;         // 1 MiB
inline constexpr size_t kImageHeaderSize = 88;
inline constexpr uint8_t kImageFormatJPEG = 1;

struct FrameHeader {
    uint16_t version = kFrameVersion;
    uint16_t type = kFrameTypeControl;
    uint16_t flags = 0;
    uint64_t seq = 0;
    uint32_t len = 0;
};

// Media sample header inside the media payload (little endian, 56 bytes):
//   0  frameSeq        u64
//   8  ptsUs           u64
//  16  captureStartUs  u64
//  24  encodeDoneUs    u64
//  32  width           u32
//  36  height          u32
//  40  isKeyframe      u8 (0 or 1)
//  41  flags           u8 (bit0 = keyframe)
//  42  reserved        u16 = 0
//  44  sizeBytes       u32 (Annex-B AU bytes following this header)
//  48  droppedFrames   u64
inline constexpr size_t kSampleHeaderSize = 56;
inline constexpr uint16_t kSampleFlagKeyframe = 0x0001;

struct SampleHeader {
    uint64_t frameSeq = 0;
    uint64_t ptsUs = 0;
    uint64_t captureStartUs = 0;
    uint64_t encodeDoneUs = 0;
    uint32_t width = 0;
    uint32_t height = 0;
    bool isKeyframe = false;
    uint16_t flags = 0;
    uint32_t sizeBytes = 0;
    uint64_t droppedFrames = 0;
};

uint16_t ReadU16LE(const uint8_t* p);
uint32_t ReadU32LE(const uint8_t* p);
uint64_t ReadU64LE(const uint8_t* p);
void WriteU16LE(uint8_t* p, uint16_t v);
void WriteU32LE(uint8_t* p, uint32_t v);
void WriteU64LE(uint8_t* p, uint64_t v);

std::vector<uint8_t> EncodeFrame(uint16_t type, uint16_t flags, uint64_t seq,
                                 const uint8_t* payload, size_t len);

// Validates the 22-byte header. Returns false and sets ocuCode/message on error.
bool DecodeFrameHeader(const uint8_t* header, FrameHeader& out, std::string& ocuCode, std::string& message);

// Serializes the 56-byte media sample header. Validates keyframe flag consistency.
void EncodeSampleHeader(const SampleHeader& header, uint8_t out[kSampleHeaderSize]);

// Builds the complete media frame payload (56-byte sample header + Annex-B AU).
// Returns false if the sample exceeds the media payload limit.
bool BuildMediaPayload(const SampleHeader& header, const uint8_t* au, size_t auSize,
                       std::vector<uint8_t>& outPayload);

// Image tap payload header (little endian, 88 bytes):
//   0  frameId            u64
//   8  ptsUs              u64 (monotonic since capture base)
//  16  capturedAtUs       u64 (monotonic arrival time since capture base)
//  24  geometryRevision   u64
//  32  sourceWidth        u32
//  36  sourceHeight       u32
//  40  imageWidth         u32
//  44  imageHeight        u32
//  48  monitorLeft        i32
//  52  monitorTop         i32
//  56  monitorRight       i32
//  60  monitorBottom      i32
//  64  dpi                u32
//  68  scalePercent       u16
//  70  format             u8 (1 = jpeg)
//  71  quality            u8 (1..100)
//  72  droppedImages      u32 (cumulative tap drop/overwrite count)
//  76  payloadBytes       u32 (JPEG bytes following this header)
//  80  flags              u32 (must be 0)
//  84  reserved           u32 (must be 0)
struct ImageHeader {
    uint64_t frameId = 0;
    uint64_t ptsUs = 0;
    uint64_t capturedAtUs = 0;
    uint64_t geometryRevision = 0;
    uint32_t sourceWidth = 0;
    uint32_t sourceHeight = 0;
    uint32_t imageWidth = 0;
    uint32_t imageHeight = 0;
    int32_t monitorLeft = 0;
    int32_t monitorTop = 0;
    int32_t monitorRight = 0;
    int32_t monitorBottom = 0;
    uint32_t dpi = 0;
    uint16_t scalePercent = 100;
    uint8_t format = kImageFormatJPEG;
    uint8_t quality = 85;
    uint32_t droppedImages = 0;
    uint32_t payloadBytes = 0;
    uint32_t flags = 0;
};

// Serializes the fixed 88-byte image header.
void EncodeImageHeader(const ImageHeader& header, uint8_t out[kImageHeaderSize]);

// Builds a complete image frame payload (88-byte header + JPEG payload).
// Rejects payloads that would exceed kMaxImagePayload.
bool BuildImagePayload(const ImageHeader& header, const uint8_t* jpeg, size_t jpegSize,
                       std::vector<uint8_t>& outPayload);

}  // namespace ocu::ipc
