#include "media/sample_queue.h"

namespace ocu::media {

SampleQueue::SampleQueue(size_t maxSamples, size_t maxBytes)
    : maxSamples_(maxSamples), maxBytes_(maxBytes) {}

bool SampleQueue::EvictOneLocked() {
    if (queue_.empty()) return false;
    // Prefer evicting the oldest non-keyframe; fall back to the oldest sample.
    auto victim = queue_.end();
    for (auto it = queue_.begin(); it != queue_.end(); ++it) {
        if (!it->keyframe) {
            victim = it;
            break;
        }
    }
    if (victim == queue_.end()) victim = queue_.begin();
    bytes_ -= victim->annexB.size();
    queue_.erase(victim);
    droppedTotal_.fetch_add(1, std::memory_order_relaxed);
    return true;
}

PushResult SampleQueue::Push(EncodedSample&& sample) {
    if (sample.annexB.empty()) return PushResult::Dropped;
    const size_t size = sample.annexB.size();
    if (size > maxBytes_) {
        droppedTotal_.fetch_add(1, std::memory_order_relaxed);
        return sample.keyframe ? PushResult::Dropped : PushResult::DroppedNonKey;
    }
    std::lock_guard<std::mutex> lock(mutex_);
    if (closed_) {
        droppedTotal_.fetch_add(1, std::memory_order_relaxed);
        return sample.keyframe ? PushResult::Dropped : PushResult::DroppedNonKey;
    }
    const auto overLimit = [&]() { return queue_.size() >= maxSamples_ || bytes_ + size > maxBytes_; };
    if (overLimit()) {
        if (!sample.keyframe) {
            // Drop incoming non-key P frame and ask encoder for an IDR.
            droppedTotal_.fetch_add(1, std::memory_order_relaxed);
            return PushResult::DroppedNonKey;
        }
        while (overLimit() && !queue_.empty()) {
            EvictOneLocked();
        }
        if (overLimit()) {
            droppedTotal_.fetch_add(1, std::memory_order_relaxed);
            return PushResult::Dropped;
        }
    }
    bytes_ += size;
    queue_.push_back(std::move(sample));
    cv_.notify_one();
    return PushResult::Enqueued;
}

bool SampleQueue::Pop(EncodedSample& out) {
    std::unique_lock<std::mutex> lock(mutex_);
    cv_.wait(lock, [&]() { return closed_ || !queue_.empty(); });
    if (queue_.empty()) return false;
    out = std::move(queue_.front());
    bytes_ -= out.annexB.size();
    queue_.pop_front();
    return true;
}

void SampleQueue::Close() {
    std::lock_guard<std::mutex> lock(mutex_);
    closed_ = true;
    queue_.clear();
    bytes_ = 0;
    cv_.notify_all();
}

void SampleQueue::Reset() {
    std::lock_guard<std::mutex> lock(mutex_);
    queue_.clear();
    bytes_ = 0;
    closed_ = false;
    droppedTotal_.store(0, std::memory_order_relaxed);
}

size_t SampleQueue::Depth() const {
    std::lock_guard<std::mutex> lock(mutex_);
    return queue_.size();
}

}  // namespace ocu::media
