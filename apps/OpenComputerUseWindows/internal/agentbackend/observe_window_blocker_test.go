package agentbackend

import (
	"strings"
	"testing"
)

func TestWindowSelectionBlockerCategories(t *testing.T) {
	screen := ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080}
	normal := observeSelNormalWindow(200)
	if got := WindowSelectionBlocker(normal, screen); got != "" {
		t.Fatalf("normal window blocker = %q, want empty", got)
	}

	minimized := observeSelNormalWindow(300)
	minimized.Minimized = true
	if got := WindowSelectionBlocker(minimized, screen); got != "minimized" {
		t.Fatalf("minimized blocker = %q", got)
	}

	hasTaskbar := observeSelNormalWindow(306)
	hasTaskbar.HasTaskbar = true
	if got := WindowSelectionBlocker(hasTaskbar, screen); got != "shell" {
		t.Fatalf("hasTaskbar blocker = %q", got)
	}

	for _, role := range []string{"taskbar", "desktop", "startMenu", "shell"} {
		shell := observeSelNormalWindow(900)
		shell.ShellRole = role
		if got := WindowSelectionBlocker(shell, screen); got != "shell" {
			t.Fatalf("role %q blocker = %q", role, got)
		}
	}

	missingPID := observeSelNormalWindow(301)
	missingPID.PID = 0
	if got := WindowSelectionBlocker(missingPID, screen); got != "missing_identity" {
		t.Fatalf("missing PID blocker = %q", got)
	}
	missingWindowID := observeSelNormalWindow(301)
	missingWindowID.WindowID = 0
	if got := WindowSelectionBlocker(missingWindowID, screen); got != "missing_identity" {
		t.Fatalf("missing windowId blocker = %q", got)
	}

	missingBounds := observeSelNormalWindow(302)
	missingBounds.Bounds = nil
	if got := WindowSelectionBlocker(missingBounds, screen); got != "missing_bounds" {
		t.Fatalf("missing bounds blocker = %q", got)
	}
	zeroBounds := observeSelNormalWindow(305)
	zeroBounds.Bounds = observeSelRect(0, 0, 0, 0)
	if got := WindowSelectionBlocker(zeroBounds, screen); got != "missing_bounds" {
		t.Fatalf("zero bounds blocker = %q", got)
	}

	offScreen := observeSelNormalWindow(304)
	offScreen.Bounds = observeSelRect(4000, 4000, 300, 300)
	if got := WindowSelectionBlocker(offScreen, screen); got != "off_screen" {
		t.Fatalf("off-screen blocker = %q", got)
	}
	if got := WindowSelectionBlocker(offScreen, ObservationRect{}); got != "" {
		t.Fatalf("zero screen should skip off-screen check, got %q", got)
	}
}

func TestObserveWindowBlockerCategories(t *testing.T) {
	desktop := observeSelDesktopObs(0)
	window := observeSelWindowObs(0, 200)
	cases := []struct {
		name     string
		selector *ObserveWindowRequest
		latest   *Observation
		want     string
	}{
		{name: "valid desktop selection", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}, latest: &desktop, want: ""},
		{name: "valid window refresh", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}, latest: &window, want: ""},
		{name: "nil selector", selector: nil, latest: &desktop, want: "missing_selector"},
		{name: "missing snapshot", selector: &ObserveWindowRequest{WindowID: 200}, latest: &desktop, want: "missing_snapshot"},
		{name: "zero window", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 0}, latest: &desktop, want: "invalid_window"},
		{name: "negative window", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: -1}, latest: &desktop, want: "invalid_window"},
		{name: "nil latest", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}, latest: nil, want: "missing_observation"},
		{name: "stale desktop snapshot", selector: &ObserveWindowRequest{SnapshotID: "snap_old", WindowID: 200}, latest: &desktop, want: "stale_snapshot"},
		{name: "stale window snapshot", selector: &ObserveWindowRequest{SnapshotID: "snap_old", WindowID: 200}, latest: &window, want: "stale_snapshot"},
		{name: "unknown window", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 999}, latest: &desktop, want: "unknown_window"},
		{name: "minimized window", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300}, latest: &desktop, want: "minimized"},
		{name: "taskbar shell", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 900}, latest: &desktop, want: "shell"},
		{name: "desktop shell", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 910}, latest: &desktop, want: "shell"},
		{name: "shell role", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 303}, latest: &desktop, want: "shell"},
		{name: "has taskbar flag", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 306}, latest: &desktop, want: "shell"},
		{name: "missing identity", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 301}, latest: &desktop, want: "missing_identity"},
		{name: "missing bounds", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 302}, latest: &desktop, want: "missing_bounds"},
		{name: "zero bounds", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 305}, latest: &desktop, want: "missing_bounds"},
		{name: "off screen", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 304}, latest: &desktop, want: "off_screen"},
		{name: "cross window", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300}, latest: &window, want: "wrong_window"},
		{
			name: "empty scope", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200},
			latest: &Observation{SnapshotID: "snap_1"}, want: "wrong_scope",
		},
		{
			name: "desktop missing desktop payload", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200},
			latest: &Observation{SnapshotID: "snap_1", Scope: "desktop"}, want: "wrong_scope",
		},
		{
			name: "window missing window id", selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200},
			latest: &Observation{SnapshotID: "snap_1", Scope: "window"}, want: "wrong_scope",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ObserveWindowBlocker(tc.selector, tc.latest); got != tc.want {
				t.Fatalf("ObserveWindowBlocker = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestObserveWindowInvalidFeedbackCategoricalAndActionable(t *testing.T) {
	desktop := observeSelDesktopObs(0)
	window := observeSelWindowObs(0, 200)
	cases := []struct {
		name     string
		selector *ObserveWindowRequest
		latest   *Observation
		token    string
		guidance string
	}{
		{
			name:     "minimized",
			selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300},
			latest:   &desktop,
			token:    "minimized",
			guidance: "visible listed window or a taskbar entry",
		},
		{
			name:     "stale snapshot",
			selector: &ObserveWindowRequest{SnapshotID: "snap_old", WindowID: 200},
			latest:   &desktop,
			token:    "stale_snapshot",
			guidance: "latest observation",
		},
		{
			name:     "unknown window",
			selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 999},
			latest:   &desktop,
			token:    "unknown_window",
			guidance: "listed windowId",
		},
		{
			name:     "shell",
			selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 900},
			latest:   &desktop,
			token:    "shell",
			guidance: "visible normal application window",
		},
		{
			name:     "cross window",
			selector: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300},
			latest:   &window,
			token:    "wrong_window",
			guidance: "same observed windowId",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			windowID, refresh, problem := validateObserveWindowSelection(tc.selector, tc.latest)
			if windowID != 0 || refresh || problem == "" {
				t.Fatalf("invalid selector result = (%d,%t,%q), want blocked", windowID, refresh, problem)
			}
			for _, want := range []string{tc.token, tc.guidance, "never guess", "do not retry"} {
				if !strings.Contains(problem, want) {
					t.Errorf("problem %q missing %q", problem, want)
				}
			}
		})
	}

	if id, refresh, problem := validateObserveWindowSelection(
		&ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}, &desktop,
	); id != 200 || refresh || problem != "" {
		t.Fatalf("valid desktop selection = (%d,%t,%q)", id, refresh, problem)
	}
	if id, refresh, problem := validateObserveWindowSelection(
		&ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}, &window,
	); id != 200 || !refresh || problem != "" {
		t.Fatalf("valid window refresh = (%d,%t,%q)", id, refresh, problem)
	}
}
