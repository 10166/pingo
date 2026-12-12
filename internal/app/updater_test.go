package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "v1.1.0", -1},
		{"v1.1.0", "1.1.0", 0},
		{"1.2.0", "v1.1.9", 1},
		{"v1.1.0-beta.1", "v1.1.0", -1},
		{"v1.1.0", "v1.1.0-rc.1", 1},
		{"v2.0", "v1.9.9", 1},
		{"v1.0.1", "v1.0", 1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestUpdateCheckerShouldAutoCheckAndThrottle(t *testing.T) {
	now := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v1.1.0","name":"PinGo v1.1.0","html_url":"https://github.com/10166/pingo/releases/tag/v1.1.0"}`))
	}))
	defer srv.Close()

	uc := NewUpdateChecker("1.0.0")
	uc.APIBaseURL = srv.URL
	uc.Now = func() time.Time { return now }

	// 1. Disabled -> never checks
	if uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: false, IntervalHours: 24}) {
		t.Fatal("expected AutoCheck=false to skip check")
	}
	if _, checked, err := uc.CheckIfDue(context.Background(), core.UpdateConfig{AutoCheck: false, IntervalHours: 24}); err != nil || checked {
		t.Fatalf("expected disabled CheckIfDue to skip, got checked=%v err=%v", checked, err)
	}

	// 2. Zero LastCheckedAt -> due immediately
	if !uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: true, IntervalHours: 24}) {
		t.Fatal("expected zero LastCheckedAt to trigger check")
	}

	// 3. Checked 23h ago with 24h interval -> throttled (zero HTTP requests)
	cfg23h := core.UpdateConfig{
		AutoCheck:     true,
		IntervalHours: 24,
		LastCheckedAt: now.Add(-23 * time.Hour),
	}
	if _, checked, err := uc.CheckIfDue(context.Background(), cfg23h); err != nil || checked {
		t.Fatalf("expected 23h elapsed to be throttled, got checked=%v err=%v", checked, err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP hits while throttled, got %d", hits.Load())
	}

	// 4. Checked 24h+1m ago -> runs check
	cfg24h := core.UpdateConfig{
		AutoCheck:     true,
		IntervalHours: 24,
		LastCheckedAt: now.Add(-24*time.Hour - time.Minute),
	}
	info, checked, err := uc.CheckIfDue(context.Background(), cfg24h)
	if err != nil || !checked || info == nil || !info.HasUpdate {
		t.Fatalf("expected due check to succeed with update, got info=%+v checked=%v err=%v", info, checked, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit, got %d", hits.Load())
	}

	// 5. Multi-day intervals: 72h & 168h
	if uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: true, IntervalHours: 72, LastCheckedAt: now.Add(-48 * time.Hour)}) {
		t.Fatal("expected 48h elapsed with 72h interval to skip")
	}
	if !uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: true, IntervalHours: 72, LastCheckedAt: now.Add(-73 * time.Hour)}) {
		t.Fatal("expected 73h elapsed with 72h interval to check")
	}
	if uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: true, IntervalHours: 168, LastCheckedAt: now.Add(-100 * time.Hour)}) {
		t.Fatal("expected 100h elapsed with 168h interval to skip")
	}
	if !uc.ShouldAutoCheck(core.UpdateConfig{AutoCheck: true, IntervalHours: 168, LastCheckedAt: now.Add(-170 * time.Hour)}) {
		t.Fatal("expected 170h elapsed with 168h interval to check")
	}
}

func TestUpdateCheckerGitHubResponses(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0: // newer release with arm64 dmg asset
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"tag_name": "v1.1.0",
				"name": "PinGo v1.1.0",
				"body": "## Highlights\n- Adaptive settings\n- Trackpad pinch zoom",
				"html_url": "https://github.com/10166/pingo/releases/tag/v1.1.0",
				"published_at": "2026-12-12T10:30:00Z",
				"assets": [
					{"name": "PinGo-v1.1.0-amd64.dmg", "browser_download_url": "https://example.com/amd64.dmg"},
					{"name": "PinGo-v1.1.0-arm64.dmg", "browser_download_url": "https://example.com/arm64.dmg"}
				]
			}`))
		case 1: // same version
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.0.0","name":"PinGo v1.0.0","html_url":"https://github.com/10166/pingo/releases/tag/v1.0.0"}`))
		case 2: // prerelease
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0-beta.1","prerelease":true}`))
		case 3: // rate limit
			w.WriteHeader(http.StatusForbidden)
		case 4: // no releases yet
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	uc := NewUpdateChecker("1.0.0")
	uc.APIBaseURL = srv.URL

	// Mode 0: Update available + selects arch DMG
	info, err := uc.Check(context.Background())
	if err != nil {
		t.Fatalf("mode 0 Check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "1.1.0" || info.TagName != "v1.1.0" {
		t.Fatalf("unexpected update info: %+v", info)
	}
	// The asset is the one of the architecture the check runs on.
	wantName := "PinGo-v1.1.0-" + runtime.GOARCH + ".dmg"
	if info.DownloadURL != "https://example.com/"+runtime.GOARCH+".dmg" || info.AssetName != wantName {
		t.Fatalf("unexpected selected asset: name=%q url=%q", info.AssetName, info.DownloadURL)
	}

	// Mode 1: Already up to date
	mode.Store(1)
	info, err = uc.Check(context.Background())
	if err != nil || info.HasUpdate {
		t.Fatalf("mode 1 expected no update, got info=%+v err=%v", info, err)
	}

	// Mode 2: Prerelease ignored
	mode.Store(2)
	info, err = uc.Check(context.Background())
	if err != nil || info.HasUpdate {
		t.Fatalf("mode 2 expected prerelease ignored, got info=%+v err=%v", info, err)
	}

	// Mode 3: Rate limit returns error
	mode.Store(3)
	if _, err := uc.Check(context.Background()); err == nil {
		t.Fatal("mode 3 expected rate-limit error")
	}

	// Mode 4: 404 treated as no releases / up-to-date
	mode.Store(4)
	info, err = uc.Check(context.Background())
	if err != nil || info.HasUpdate {
		t.Fatalf("mode 4 expected up-to-date on 404, got info=%+v err=%v", info, err)
	}
}
