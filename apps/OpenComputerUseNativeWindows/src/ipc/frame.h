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
inline constexpr size_t kMaxControlPayload = 1024 * 1024;       // 1 MiB
inline constexpr size_t kMaxMediaPayload = 8 * 1024 * 1024;     // 8 MiB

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

}  // namespace ocu::ipc
