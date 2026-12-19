#pragma once

#include <atomic>
#include <condition_variable>
#include <cstddef>
#include <cstdint>
#include <deque>
#include <mutex>
#include <vector>

namespace ocu::media {

struct EncodedSample {
    uint64_t frameSeq = 0;
    uint64_t ptsUs = 0;
    uint64_t captureStartUs = 0;
    uint64_t encodeDoneUs = 0;
    uint64_t droppedFrames = 0;
    uint32_t width = 0;
    uint32_t height = 0;
    bool keyframe = false;
    std::vector<uint8_t> annexB;
};

enum class PushResult {
    Enqueued,
    DroppedNonKey,  // caller should request an IDR
    Dropped,        // dropped keyframe/oversized sample
};

// Bounded, non-blocking-for-producer queue between encoder and media writer.
// On overflow: incoming non-keyframes are dropped; incoming keyframes evict
// queued non-keyframes first, then queued keyframes, so keyframes are kept.
class SampleQueue {
public:
    SampleQueue(size_t maxSamples, size_t maxBytes);
    SampleQueue(const SampleQueue&) = delete;
    SampleQueue& operator=(const SampleQueue&) = delete;

    PushResult Push(EncodedSample&& sample);
    bool Pop(EncodedSample& out);  // blocks; returns false once closed and empty
    void Close();                  // discards queued samples and wakes waiter
    void Reset();                  // clears queue, dropped counter and reopens for a new capture
    uint64_t DroppedTotal() const { return droppedTotal_.load(); }
    size_t Depth() const;

private:
    bool EvictOneLocked();  // returns false if empty

    mutable std::mutex mutex_;
    std::condition_variable cv_;
    std::deque<EncodedSample> queue_;
    size_t bytes_ = 0;
    size_t maxSamples_;
    size_t maxBytes_;
    bool closed_ = false;
    std::atomic<uint64_t> droppedTotal_{0};
};

}  // namespace ocu::media
