package uplink_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink/uplink"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

type fakeSender struct {
	mu           sync.Mutex
	sent         []realtimelink.RealtimeVideoFrame
	errByData    map[string]error
	block        chan struct{}
	enabledCalls []bool
}

func (f *fakeSender) SendVideoFrame(frame realtimelink.RealtimeVideoFrame) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errByData[string(frame.Data)]; err != nil {
		return err
	}
	f.sent = append(f.sent, frame)
	return nil
}

func (f *fakeSender) SetVideoEnabled(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabledCalls = append(f.enabledCalls, enabled)
	return nil
}

func (f *fakeSender) sentSnapshot() []realtimelink.RealtimeVideoFrame {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]realtimelink.RealtimeVideoFrame(nil), f.sent...)
}

func (f *fakeSender) enabledSnapshot() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.enabledCalls...)
}

func waitFor(t *testing.T, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestUplinkKeyframeQueueAndErrors(t *testing.T) {
	sender := &fakeSender{
		errByData: map[string]error{
			"bad": errors.New("send failed"),
		},
	}
	u, err := uplink.New(sender, uplink.Config{MaxQueue: 2, RequireKeyFrame: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := u.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(u.Close)

	if u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("delta0")}) {
		t.Fatal("non-keyframe accepted before first keyframe")
	}
	if u.Stats().DroppedKeyFrame != 1 {
		t.Fatalf("DroppedKeyFrame = %d", u.Stats().DroppedKeyFrame)
	}
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("key1"), KeyFrame: true}) {
		t.Fatal("keyframe rejected")
	}
	waitFor(t, "keyframe sent", func() bool { return len(sender.sentSnapshot()) == 1 })
	if !sender.sentSnapshot()[0].KeyFrame {
		t.Fatal("first sent frame was not keyframe")
	}
	// A send error is recorded but does not stop the worker.
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("bad")}) {
		t.Fatal("bad frame not enqueued")
	}
	waitFor(t, "send error recorded", func() bool { return u.Stats().SendErrors == 1 })
	if u.Stats().LastErrorCode != "realtime/send_video_failed" {
		t.Fatalf("LastErrorCode = %q", u.Stats().LastErrorCode)
	}
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("delta1")}) {
		t.Fatal("delta rejected after keyframe")
	}
	waitFor(t, "delta sent", func() bool { return len(sender.sentSnapshot()) == 2 })

	// Queue overflow: block the worker on a keyframe, fill queue, then push a
	// newer frame so the oldest non-keyframe is dropped.
	block := make(chan struct{})
	sender.mu.Lock()
	sender.block = block
	sender.mu.Unlock()
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("key2"), KeyFrame: true}) {
		t.Fatal("key2 rejected")
	}
	time.Sleep(20 * time.Millisecond) // let worker pick up key2 and block
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("q1")}) ||
		!u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("q2")}) {
		t.Fatal("queue frames rejected")
	}
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("q3")}) {
		t.Fatal("overflow frame rejected")
	}
	if u.Stats().DroppedQueue != 1 {
		t.Fatalf("DroppedQueue = %d, want 1", u.Stats().DroppedQueue)
	}
	close(block)
	waitFor(t, "queued frames sent", func() bool { return len(sender.sentSnapshot()) == 5 })
	sent := sender.sentSnapshot()
	if string(sent[2].Data) != "key2" || string(sent[3].Data) != "q2" || string(sent[4].Data) != "q3" {
		t.Fatalf("sent order = %q,%q,%q", sent[2].Data, sent[3].Data, sent[4].Data)
	}
}

func TestUplinkRateLimitAndEnableDisable(t *testing.T) {
	now := time.Unix(100, 0)
	sender := &fakeSender{}
	u, err := uplink.New(sender, uplink.Config{
		MaxQueue:        2,
		MaxFPS:          2,
		RequireKeyFrame: true,
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := u.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(u.Close)

	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("k1"), KeyFrame: true}) {
		t.Fatal("k1 rejected")
	}
	waitFor(t, "k1 sent", func() bool { return len(sender.sentSnapshot()) == 1 })
	now = now.Add(100 * time.Millisecond)
	if u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("d1")}) {
		t.Fatal("frame accepted inside rate interval")
	}
	if u.Stats().DroppedRate != 1 {
		t.Fatalf("DroppedRate = %d", u.Stats().DroppedRate)
	}
	now = now.Add(600 * time.Millisecond)
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("d2")}) {
		t.Fatal("d2 rejected after interval")
	}
	waitFor(t, "d2 sent", func() bool { return len(sender.sentSnapshot()) == 2 })

	if err := u.SetEnabled(false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if u.Enabled() {
		t.Fatal("uplink still enabled")
	}
	if u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("k2"), KeyFrame: true}) {
		t.Fatal("frame accepted while disabled")
	}
	if err := u.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("d3")}) {
		t.Fatal("non-keyframe accepted after re-enable")
	}
	now = now.Add(time.Second)
	if !u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("k3"), KeyFrame: true}) {
		t.Fatal("k3 rejected after re-enable")
	}
	waitFor(t, "k3 sent", func() bool { return len(sender.sentSnapshot()) == 3 })
	calls := sender.enabledSnapshot()
	if len(calls) != 2 || calls[0] != false || calls[1] != true {
		t.Fatalf("enabled calls = %+v", calls)
	}
	u.Close()
	u.Close() // idempotent
	if u.Push(realtimelink.RealtimeVideoFrame{Data: []byte("after"), KeyFrame: true}) {
		t.Fatal("frame accepted after Close")
	}
	if err := u.Start(context.Background()); !errors.Is(err, realtimelink.ErrBridgeState) {
		t.Fatalf("Start after Close error = %v", err)
	}
}

type fakeImageSource struct {
	mu    sync.Mutex
	img   rtmedia.EncodedImage
	valid bool
}

func (f *fakeImageSource) set(img rtmedia.EncodedImage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.img = img
	f.valid = true
}

func (f *fakeImageSource) Latest() (rtmedia.EncodedImage, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.img, f.valid
}

func TestSamplerRateDedupAndFormat(t *testing.T) {
	src := &fakeImageSource{}
	now := time.Unix(200, 0)
	s, err := uplink.NewSampler(src, "", 2)
	if err != nil {
		t.Fatalf("NewSampler: %v", err)
	}
	s.Now = func() time.Time { return now }

	src.set(rtmedia.EncodedImage{FrameMeta: rtmedia.FrameMeta{FrameID: 1, Format: rtmedia.FormatJPEG}, Data: []byte{0xff, 0xd8, 1}})
	frame, ok := s.Next()
	if !ok || frame.Codec != realtimelink.VideoCodecJPEG || frame.Source != realtimelink.SourceScreen || string(frame.Data) != string([]byte{0xff, 0xd8, 1}) {
		t.Fatalf("first frame = %+v ok=%v", frame, ok)
	}
	now = now.Add(600 * time.Millisecond)
	if _, ok := s.Next(); ok {
		t.Fatal("same frame ID was sampled twice")
	}
	src.set(rtmedia.EncodedImage{FrameMeta: rtmedia.FrameMeta{FrameID: 2, Format: rtmedia.FormatPNG}, Data: []byte{0x89, 0x50}})
	now = now.Add(600 * time.Millisecond)
	if _, ok := s.Next(); ok {
		t.Fatal("PNG frame accepted by JPEG sampler")
	}
	src.set(rtmedia.EncodedImage{FrameMeta: rtmedia.FrameMeta{FrameID: 3, Format: rtmedia.FormatJPEG}, Data: []byte{0xff, 0xd8, 3}})
	now = now.Add(600 * time.Millisecond)
	frame, ok = s.Next()
	if !ok || string(frame.Data) != string([]byte{0xff, 0xd8, 3}) {
		t.Fatalf("third frame = %+v ok=%v", frame, ok)
	}
	src.set(rtmedia.EncodedImage{FrameMeta: rtmedia.FrameMeta{FrameID: 4, Format: rtmedia.FormatJPEG}, Data: []byte{0xff, 0xd8, 4}})
	now = now.Add(100 * time.Millisecond)
	if _, ok := s.Next(); ok {
		t.Fatal("frame accepted inside sampler rate interval")
	}
}

func TestUplinkValidation(t *testing.T) {
	if _, err := uplink.New(nil, uplink.Config{}); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("nil sender error = %v", err)
	}
	sender := &fakeSender{}
	if _, err := uplink.New(sender, uplink.Config{MaxQueue: 100}); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("bad MaxQueue error = %v", err)
	}
	if _, err := uplink.New(sender, uplink.Config{MaxFPS: 100}); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("bad MaxFPS error = %v", err)
	}
	if _, err := uplink.NewSampler(nil, "", 1); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("nil source error = %v", err)
	}
	if _, err := uplink.NewSampler(&fakeImageSource{}, "bad", 1); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("bad source error = %v", err)
	}
	if _, err := uplink.NewSampler(&fakeImageSource{}, "", 100); !errors.Is(err, realtimelink.ErrInvalidConfig) {
		t.Fatalf("bad sampler fps error = %v", err)
	}
}
