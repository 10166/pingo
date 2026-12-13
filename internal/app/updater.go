package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/10166/pingo/internal/core"
)

const (
	DefaultGitHubOwner     = "10166"
	DefaultGitHubRepo      = "pingo"
	DefaultGitHubAPIBase   = "https://api.github.com"
	MinUpdateIntervalHours = 24
	maxReleaseJSONBytes    = 1 << 20 // 1 MiB
)

// UpdateChecker queries GitHub Releases for newer PinGo versions with interval throttling.
type UpdateChecker struct {
	Owner          string
	Repo           string
	APIBaseURL     string
	CurrentVersion string
	HTTPClient     *http.Client
	Now            func() time.Time
}

// NewUpdateChecker constructs an UpdateChecker pointing at 10166/pingo on GitHub.
func NewUpdateChecker(currentVersion string) *UpdateChecker {
	return &UpdateChecker{
		Owner:          DefaultGitHubOwner,
		Repo:           DefaultGitHubRepo,
		APIBaseURL:     DefaultGitHubAPIBase,
		CurrentVersion: NormalizeVersion(currentVersion),
		HTTPClient:     &http.Client{Timeout: 10 * time.Second},
		Now:            time.Now,
	}
}

func (u *UpdateChecker) now() time.Time {
	if u != nil && u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (u *UpdateChecker) client() *http.Client {
	if u != nil && u.HTTPClient != nil {
		return u.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// ShouldAutoCheck reports whether an automatic background update check should run now.
func (u *UpdateChecker) ShouldAutoCheck(cfg core.UpdateConfig) bool {
	if !cfg.AutoCheck {
		return false
	}
	hours := cfg.IntervalHours
	if hours < MinUpdateIntervalHours {
		hours = MinUpdateIntervalHours
	}
	if cfg.LastCheckedAt.IsZero() {
		return true
	}
	return u.now().Sub(cfg.LastCheckedAt) >= time.Duration(hours)*time.Hour
}

// CheckIfDue runs Check only when ShouldAutoCheck(cfg) returns true.
// It returns (info, checked, err). When throttled, checked is false and zero network requests are made.
func (u *UpdateChecker) CheckIfDue(ctx context.Context, cfg core.UpdateConfig) (*core.UpdateInfo, bool, error) {
	if !u.ShouldAutoCheck(cfg) {
		return nil, false, nil
	}
	info, err := u.Check(ctx)
	return info, true, err
}

type githubReleasePayload struct {
	TagName     string               `json:"tag_name"`
	Name        string               `json:"name"`
	Body        string               `json:"body"`
	HTMLURL     string               `json:"html_url"`
	Draft       bool                 `json:"draft"`
	Prerelease  bool                 `json:"prerelease"`
	PublishedAt time.Time            `json:"published_at"`
	Assets      []githubReleaseAsset `json:"assets"`
}

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// Check queries GitHub Releases (/repos/{owner}/{repo}/releases/latest) immediately.
func (u *UpdateChecker) Check(ctx context.Context) (*core.UpdateInfo, error) {
	owner := strings.TrimSpace(u.Owner)
	if owner == "" {
		owner = DefaultGitHubOwner
	}
	repo := strings.TrimSpace(u.Repo)
	if repo == "" {
		repo = DefaultGitHubRepo
	}
	baseURL := strings.TrimRight(strings.TrimSpace(u.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultGitHubAPIBase
	}

	cur := NormalizeVersion(u.CurrentVersion)
	now := u.now()
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", baseURL, owner, repo)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("构造更新请求失败: %w", err)
	}
	uaVer := cur
	if uaVer == "" {
		uaVer = "dev"
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "PinGo/"+uaVer)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := u.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 GitHub 失败: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return &core.UpdateInfo{
			CurrentVersion: cur,
			LatestVersion:  cur,
			HasUpdate:      false,
			CheckedAt:      now,
		}, nil
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, errors.New("GitHub API 请求频率受限，请稍后再试")
	default:
		return nil, fmt.Errorf("GitHub Release 请求失败 (HTTP %d)", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseJSONBytes))
	if err != nil {
		return nil, fmt.Errorf("读取更新信息失败: %w", err)
	}

	var rel githubReleasePayload
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, fmt.Errorf("解析更新信息失败: %w", err)
	}

	if rel.Draft || rel.Prerelease {
		return &core.UpdateInfo{
			CurrentVersion: cur,
			LatestVersion:  cur,
			CheckedAt:      now,
		}, nil
	}

	latest := NormalizeVersion(rel.TagName)
	if latest == "" {
		latest = NormalizeVersion(rel.Name)
	}
	assetName, downloadURL := selectReleaseAsset(rel.Assets, rel.HTMLURL, runtime.GOOS, runtime.GOARCH)
	releaseName := strings.TrimSpace(rel.Name)
	if releaseName == "" {
		releaseName = rel.TagName
	}

	hasUpdate := latest != "" && CompareSemver(cur, latest) < 0
	return &core.UpdateInfo{
		CurrentVersion:   cur,
		LatestVersion:    latest,
		TagName:          strings.TrimSpace(rel.TagName),
		ReleaseName:      releaseName,
		Notes:            strings.TrimSpace(rel.Body),
		HTMLURL:          strings.TrimSpace(rel.HTMLURL),
		DownloadURL:      downloadURL,
		AssetName:        assetName,
		PublishedAt:      rel.PublishedAt,
		HasUpdate:        hasUpdate,
		HasUpdatePackage: hasUpdate && hasUpdatePackage(rel.Assets, latest, runtime.GOOS, runtime.GOARCH),
		CheckedAt:        now,
	}, nil
}

// Only offer in-place installation for releases containing both MyGo files
// for this build. The installer independently verifies the archive signature.
func hasUpdatePackage(assets []githubReleaseAsset, version, goos, arch string) bool {
	target := goos + "-" + arch
	var manifest, archive bool
	for _, a := range assets {
		switch a.Name {
		case "update-" + target + ".json":
			manifest = true
		case "pingo-" + version + "-" + target + ".tar.gz":
			archive = true
		}
	}
	return manifest && archive
}

func selectReleaseAsset(assets []githubReleaseAsset, fallbackHTMLURL, goos, arch string) (name, url string) {
	url = strings.TrimSpace(fallbackHTMLURL)
	best := 0
	for _, a := range assets {
		n := strings.ToLower(a.Name)
		if strings.TrimSpace(a.BrowserDownloadURL) == "" {
			continue
		}
		score := 0
		switch {
		case goos == "darwin" && strings.HasSuffix(n, ".dmg"):
			score = 1
		case goos == "windows" && strings.HasSuffix(n, ".exe"):
			score = 2
			if strings.Contains(n, "setup") || strings.Contains(n, "installer") {
				score = 3
			}
		case goos == "windows" && strings.HasSuffix(n, ".zip") && (strings.Contains(n, "windows") || strings.Contains(n, "win64")):
			score = 1
		default:
			continue
		}
		target := ""
		for _, token := range strings.FieldsFunc(n, func(r rune) bool { return strings.ContainsRune("-_. ", r) }) {
			switch token {
			case "amd64", "x64", "x86_64":
				target = "amd64"
			case "arm64", "aarch64":
				target = "arm64"
			case "386", "x86":
				target = "386"
			}
		}
		if strings.Contains(n, "x86_64") {
			target = "amd64"
		}
		if target != "" {
			if target != arch {
				continue
			}
			score += 4
		}
		if score > best {
			best, name, url = score, a.Name, a.BrowserDownloadURL
		}
	}
	return
}

// NormalizeVersion strips whitespace and a leading "v"/"V" prefix.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return strings.TrimSpace(v)
}

// CompareSemver compares two semantic version strings (ignoring leading "v").
// Returns -1 if a < b, 0 if a == b, and +1 if a > b.
func CompareSemver(a, b string) int {
	aCore, aPre := splitSemver(NormalizeVersion(a))
	bCore, bPre := splitSemver(NormalizeVersion(b))

	for i := 0; i < 3; i++ {
		if aCore[i] < bCore[i] {
			return -1
		}
		if aCore[i] > bCore[i] {
			return 1
		}
	}

	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "" && bPre != "":
		return 1 // stable > prerelease
	case aPre != "" && bPre == "":
		return -1
	case aPre < bPre:
		return -1
	case aPre > bPre:
		return 1
	default:
		return 0
	}
}

func splitSemver(v string) ([3]int, string) {
	var nums [3]int
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	var pre string
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			nums[i] = n
		}
	}
	return nums, pre
}
