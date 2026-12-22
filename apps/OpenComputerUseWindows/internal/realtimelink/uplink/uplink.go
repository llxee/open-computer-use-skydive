// Package uplink provides transport-agnostic, bounded video frame delivery
// from capture/image sources to a realtimelink session. It performs no
// capture, encoding, logging or persistence; callers supply memory-only frames
// and must respect the host capture gating/authorization policy.
package uplink

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

const (
	DefaultMaxQueue = 4
	MaxQueueLimit   = 32
	MinMaxFPS       = 1
	MaxMaxFPS       = 30
)

// Config bounds the uplink queue and pacing.
type Config struct {
	// MaxQueue is the number of pending frames; default 4, range 1..32.
	MaxQueue int
	// MaxFPS enforces a minimum interval between accepted frames (0 = unlimited).
	MaxFPS int
	// RequireKeyFrame drops non-keyframes until the first keyframe after start
	// or after re-enabling video. Useful for H.264 providers.
	RequireKeyFrame bool
	// Now is an optional clock for tests; defaults to time.Now.
	Now func() time.Time
}

// Stats is a sanitized uplink counter snapshot. It never contains frame bytes.
type Stats struct {
	Enqueued        uint64
	Sent            uint64
	DroppedQueue    uint64
	DroppedRate     uint64
	DroppedKeyFrame uint64
	SendErrors      uint64
	BytesSent       uint64
	LastErrorCode   string
}

// Uplink owns a bounded queue and a single sender goroutine. Push never blocks
// on network I/O.
type Uplink struct {
	sender     realtimelink.VideoFrameSender
	controller realtimelink.VideoStreamController
	cfg        Config

	mu         sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	started    bool
	closed     bool
	enabled    bool
	waitingKey bool
	lastAccept time.Time
	queue      []realtimelink.RealtimeVideoFrame
	wake       chan struct{}
	done       chan struct{}
	stats      Stats
}

// New creates an idle uplink. Start must be called before frames are sent.
func New(sender realtimelink.VideoFrameSender, cfg Config) (*Uplink, error) {
	if sender == nil {
		return nil, fmt.Errorf("%w: sender is required", realtimelink.ErrInvalidConfig)
	}
	maxQueue := cfg.MaxQueue
	if maxQueue == 0 {
		maxQueue = DefaultMaxQueue
	}
	if maxQueue < 1 || maxQueue > MaxQueueLimit {
		return nil, fmt.Errorf("%w: MaxQueue %d out of range 1..%d", realtimelink.ErrInvalidConfig, maxQueue, MaxQueueLimit)
	}
	if cfg.MaxFPS < 0 || cfg.MaxFPS > MaxMaxFPS {
		return nil, fmt.Errorf("%w: MaxFPS %d out of range 0..%d", realtimelink.ErrInvalidConfig, cfg.MaxFPS, MaxMaxFPS)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.MaxQueue = maxQueue
	controller, _ := sender.(realtimelink.VideoStreamController)
	u := &Uplink{
		sender:     sender,
		controller: controller,
		cfg:        cfg,
		enabled:    true,
		waitingKey: cfg.RequireKeyFrame,
		wake:       make(chan struct{}, 1),
		done:       make(chan struct{}),
	}
	return u, nil
}

// Start launches the sender goroutine.
func (u *Uplink) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return fmt.Errorf("%w: uplink is closed", realtimelink.ErrBridgeState)
	}
	if u.started {
		return fmt.Errorf("%w: uplink already started", realtimelink.ErrBridgeState)
	}
	u.ctx, u.cancel = context.WithCancel(ctx)
	u.started = true
	go u.worker()
	return nil
}

// Push enqueues one frame without blocking. It returns false when the frame
// is rejected (disabled, closed, rate-limited, or waiting for a keyframe).
func (u *Uplink) Push(frame realtimelink.RealtimeVideoFrame) bool {
	if len(frame.Data) == 0 {
		return false
	}
	u.mu.Lock()
	if u.closed || !u.enabled {
		u.mu.Unlock()
		return false
	}
	now := u.cfg.Now()
	if u.cfg.MaxFPS > 0 && !u.lastAccept.IsZero() {
		interval := time.Second / time.Duration(u.cfg.MaxFPS)
		if now.Sub(u.lastAccept) < interval {
			u.stats.DroppedRate++
			u.mu.Unlock()
			return false
		}
	}
	if u.cfg.RequireKeyFrame && u.waitingKey && !frame.KeyFrame {
		u.stats.DroppedKeyFrame++
		u.mu.Unlock()
		return false
	}
	u.lastAccept = now
	if len(u.queue) >= u.cfg.MaxQueue {
		// Prefer dropping an older non-keyframe so a pending keyframe can
		// establish decoder state; otherwise drop the oldest frame.
		dropIdx := 0
		for i, queued := range u.queue {
			if !queued.KeyFrame {
				dropIdx = i
				break
			}
		}
		u.queue = append(u.queue[:dropIdx], u.queue[dropIdx+1:]...)
		u.stats.DroppedQueue++
	}
	u.queue = append(u.queue, frame)
	u.stats.Enqueued++
	u.mu.Unlock()
	select {
	case u.wake <- struct{}{}:
	default:
	}
	return true
}

func (u *Uplink) worker() {
	defer close(u.done)
	for {
		u.mu.Lock()
		if len(u.queue) == 0 {
			if u.closed {
				u.mu.Unlock()
				return
			}
			u.mu.Unlock()
			select {
			case <-u.ctx.Done():
				return
			case <-u.wake:
				continue
			}
		}
		frame := u.queue[0]
		u.queue = u.queue[1:]
		waitingKey := u.waitingKey
		u.mu.Unlock()

		if u.cfg.RequireKeyFrame && waitingKey && !frame.KeyFrame {
			u.mu.Lock()
			u.stats.DroppedKeyFrame++
			u.mu.Unlock()
			continue
		}
		if err := u.sender.SendVideoFrame(frame); err != nil {
			code := "realtime/send_video_failed"
			var rtErr *realtimelink.Error
			if errors.As(err, &rtErr) && rtErr.Code != "" {
				code = rtErr.Code
			}
			u.mu.Lock()
			u.stats.SendErrors++
			u.stats.LastErrorCode = code
			if code == "realtime/moss_keyframe_required" && u.cfg.RequireKeyFrame {
				u.waitingKey = true
			}
			u.mu.Unlock()
			continue
		}
		u.mu.Lock()
		u.stats.Sent++
		u.stats.BytesSent += uint64(len(frame.Data))
		if u.cfg.RequireKeyFrame && frame.KeyFrame {
			u.waitingKey = false
		}
		u.mu.Unlock()
	}
}

// SetEnabled toggles the uplink and, when supported, forwards to the provider
// video switch. Disabling clears pending frames; re-enabling waits for a
// keyframe when RequireKeyFrame is set.
func (u *Uplink) SetEnabled(enabled bool) error {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return fmt.Errorf("%w: uplink is closed", realtimelink.ErrBridgeState)
	}
	controller := u.controller
	u.mu.Unlock()
	if controller != nil {
		if err := controller.SetVideoEnabled(enabled); err != nil {
			return err
		}
	}
	u.mu.Lock()
	u.enabled = enabled
	if !enabled {
		u.queue = nil
	}
	if u.cfg.RequireKeyFrame {
		u.waitingKey = true
	}
	u.mu.Unlock()
	return nil
}

// Enabled reports whether the uplink currently accepts frames.
func (u *Uplink) Enabled() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.enabled && !u.closed
}

// Stats returns a snapshot of sanitized counters.
func (u *Uplink) Stats() Stats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stats
}

// Close stops the worker and drops pending frames. It is idempotent.
func (u *Uplink) Close() {
	u.mu.Lock()
	if u.closed {
		started := u.started
		u.mu.Unlock()
		if started {
			<-u.done
		}
		return
	}
	u.closed = true
	u.enabled = false
	u.queue = nil
	started := u.started
	cancel := u.cancel
	u.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if started {
		<-u.done
	}
}

// ImageSource is the minimal image buffer surface needed by Sampler; it is
// satisfied by *rtmedia.ImageBuffer.
type ImageSource interface {
	Latest() (rtmedia.EncodedImage, bool)
}

// Sampler samples the latest buffered JPEG frame at a bounded rate and
// deduplicates unchanged frame IDs. It never mutates the source buffer.
type Sampler struct {
	Source     ImageSource
	SourceName string
	MaxFPS     int
	Now        func() time.Time

	mu          sync.Mutex
	lastSample  time.Time
	lastFrameID uint64
}

// NewSampler validates the source and bounds.
func NewSampler(source ImageSource, sourceName string, maxFPS int) (*Sampler, error) {
	if source == nil {
		return nil, fmt.Errorf("%w: image source is required", realtimelink.ErrInvalidConfig)
	}
	if sourceName == "" {
		sourceName = realtimelink.SourceScreen
	}
	if sourceName != realtimelink.SourceScreen && sourceName != realtimelink.SourceCamera {
		return nil, fmt.Errorf("%w: invalid source %q", realtimelink.ErrInvalidConfig, sourceName)
	}
	if maxFPS == 0 {
		maxFPS = 1
	}
	if maxFPS < MinMaxFPS || maxFPS > MaxMaxFPS {
		return nil, fmt.Errorf("%w: MaxFPS %d out of range %d..%d", realtimelink.ErrInvalidConfig, maxFPS, MinMaxFPS, MaxMaxFPS)
	}
	return &Sampler{
		Source:     source,
		SourceName: sourceName,
		MaxFPS:     maxFPS,
		Now:        time.Now,
	}, nil
}

// Next returns the latest buffered JPEG as a RealtimeVideoFrame when it is a
// new frame and the rate limit allows it.
func (s *Sampler) Next() (realtimelink.RealtimeVideoFrame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowFn := s.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	if !s.lastSample.IsZero() {
		interval := time.Second / time.Duration(s.MaxFPS)
		if now.Sub(s.lastSample) < interval {
			return realtimelink.RealtimeVideoFrame{}, false
		}
	}
	img, ok := s.Source.Latest()
	if !ok || len(img.Data) == 0 || img.Format != rtmedia.FormatJPEG {
		return realtimelink.RealtimeVideoFrame{}, false
	}
	if img.FrameID != 0 && img.FrameID == s.lastFrameID {
		return realtimelink.RealtimeVideoFrame{}, false
	}
	s.lastSample = now
	s.lastFrameID = img.FrameID
	return realtimelink.RealtimeVideoFrame{
		Source: s.SourceName,
		Codec:  realtimelink.VideoCodecJPEG,
		Data:   img.Data,
	}, true
}
