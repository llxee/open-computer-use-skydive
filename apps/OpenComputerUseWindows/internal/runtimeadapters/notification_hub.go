package runtimeadapters

import (
	"context"
	"encoding/json"
	"sync"
)

// notificationHub owns the adapter's single ControlTransport notification
// subscription and fans notifications out to event subscribers and to
// per-action waiters. It never logs or retains raw notification params.
type notificationHub struct {
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	onNotify func(Notification)

	mu         sync.Mutex
	closed     bool
	subs       map[uint64]chan Notification
	nextSub    uint64
	waiters    map[string]map[uint64]chan Notification
	nextWaiter uint64
}

func newNotificationHub(parent context.Context, transport ControlTransport, onNotify func(Notification)) (*notificationHub, error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	ch, err := transport.SubscribeNotifications(ctx)
	if err != nil {
		cancel()
		return nil, wrapCallError("notifications.subscribe", err)
	}
	if ch == nil {
		cancel()
		return nil, &Error{
			Code:    CodeTransport,
			Message: "notifications.subscribe returned no channel",
			Err:     joinCause(ErrTransport, nil),
		}
	}
	h := &notificationHub{
		ctx:      ctx,
		cancel:   cancel,
		done:     make(chan struct{}),
		onNotify: onNotify,
		subs:     make(map[uint64]chan Notification),
		waiters:  make(map[string]map[uint64]chan Notification),
	}
	go h.run(ch)
	return h, nil
}

func (h *notificationHub) run(in <-chan Notification) {
	defer func() {
		close(h.done)
		h.mu.Lock()
		h.closed = true
		for id, ch := range h.subs {
			close(ch)
			delete(h.subs, id)
		}
		for id, chs := range h.waiters {
			for _, ch := range chs {
				close(ch)
			}
			delete(h.waiters, id)
		}
		h.mu.Unlock()
	}()
	for {
		select {
		case <-h.ctx.Done():
			return
		case n, ok := <-in:
			if !ok {
				return
			}
			if h.onNotify != nil {
				h.onNotify(n)
			}
			h.dispatch(n)
		}
	}
}

func (h *notificationHub) dispatch(n Notification) {
	method := normalizeNotificationMethod(n.Method)
	waiterKey := ""
	if method == "action.result" || method == "consent.required" {
		waiterKey = notificationActionID(n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if waiterKey != "" {
		for _, ch := range h.waiters[waiterKey] {
			sendLatestNotification(ch, n)
		}
	}
	for _, ch := range h.subs {
		sendLatestNotification(ch, n)
	}
}

func sendLatestNotification(ch chan Notification, n Notification) {
	select {
	case ch <- n:
		return
	default:
	}
	// Keep the most recent notification when a consumer is slow; stale
	// intermediate events are less useful than the newest action outcome.
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- n:
	default:
	}
}

func (h *notificationHub) subscribe() (uint64, <-chan Notification, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return 0, nil, false
	}
	h.nextSub++
	id := h.nextSub
	ch := make(chan Notification, 64)
	h.subs[id] = ch
	return id, ch, true
}

func (h *notificationHub) unsubscribe(id uint64) {
	h.mu.Lock()
	delete(h.subs, id)
	h.mu.Unlock()
}

func (h *notificationHub) addWaiter(runtimeActionID string) (uint64, <-chan Notification, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return 0, nil, false
	}
	h.nextWaiter++
	id := h.nextWaiter
	ch := make(chan Notification, 8)
	group := h.waiters[runtimeActionID]
	if group == nil {
		group = make(map[uint64]chan Notification)
		h.waiters[runtimeActionID] = group
	}
	group[id] = ch
	return id, ch, true
}

func (h *notificationHub) removeWaiter(runtimeActionID string, id uint64) {
	h.mu.Lock()
	if group := h.waiters[runtimeActionID]; group != nil {
		delete(group, id)
		if len(group) == 0 {
			delete(h.waiters, runtimeActionID)
		}
	}
	h.mu.Unlock()
}

func (h *notificationHub) close() {
	h.cancel()
	<-h.done
}

// notificationActionID extracts only the actionId field for waiter routing;
// malformed notifications are ignored here and validated during translation.
func notificationActionID(n Notification) string {
	if len(n.Params) == 0 {
		return ""
	}
	var obj struct {
		ActionID string `json:"actionId"`
	}
	if err := json.Unmarshal(n.Params, &obj); err != nil {
		return ""
	}
	return obj.ActionID
}
