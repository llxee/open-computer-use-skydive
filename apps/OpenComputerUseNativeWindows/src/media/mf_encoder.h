#pragma once

#include <d3d11.h>

#include <cstdint>
#include <memory>
#include <string>
#include <vector>

namespace ocu::media {

// Filled from MFTEnumEx enumeration/probing (no capture or encoding is started).
struct EncoderProbe {
    bool hasHardware = false;  // usable synchronous hardware H.264 encoder MFT
    bool hasSoftware = false;  // usable synchronous software H.264 encoder MFT
    bool hardwareEnumerated = false;
    bool softwareEnumerated = false;
};

// Media Foundation H.264 encoder (MFTEnumEx + IMFTransform).
// Tries hardware MFT first when requested, falls back to a software MFT.
// Only synchronous MFTs (MF_TRANSFORM_ASYNC == 0) are used; async hardware
// MFTs are reported through Initialize failure and trigger the software path.
class MfH264Encoder {
public:
    MfH264Encoder();
    ~MfH264Encoder();
    MfH264Encoder(const MfH264Encoder&) = delete;
    MfH264Encoder& operator=(const MfH264Encoder&) = delete;

    static EncoderProbe Probe();

    // Enumerates and configures an encoder (NV12 input, H.264 output, no B
    // frames, GOP = 2s, low latency). preferHardware falls back to software.
    bool Initialize(bool preferHardware, int width, int height, int fps, int bitrateKbps,
                    ID3D11Device* d3dDevice, std::string& err);

    // Encodes one NV12 frame (contiguous width*height*3/2). Returns true if
    // the call succeeded; producedOutput/annexB/isKeyframe describe any output AU.
    bool Encode(const uint8_t* nv12, size_t nv12Size, uint64_t ptsUs, int64_t duration100ns,
                bool forceKeyframe, bool& producedOutput, std::vector<uint8_t>& annexB,
                bool& isKeyframe, std::string& err);

    bool SetBitrateKbps(int bitrateKbps);
    bool hardware() const;
    bool valid() const;
    void Shutdown();

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace ocu::media
