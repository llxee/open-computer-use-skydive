#pragma once

namespace ocu {

inline constexpr const char* kHelperVersion = "0.1.0";
inline constexpr const char* kApiVersion = "0.1";
inline constexpr const char* kProtocolVersion = "0.1";

inline constexpr int kFpsMax = 30;
inline constexpr int kMaxLongEdge = 1920;
inline constexpr int kBitrateKbpsMin = 4000;
inline constexpr int kBitrateKbpsMax = 6000;
inline constexpr int kDefaultBitrateKbps = 5000;
inline constexpr int kGopSeconds = 2;

}  // namespace ocu
