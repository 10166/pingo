package core

import "time"

// UpdateInfo describes the result of checking GitHub Releases for a newer PinGo build.
type UpdateInfo struct {
	CurrentVersion   string    `json:"current_version"`
	LatestVersion    string    `json:"latest_version"`
	TagName          string    `json:"tag_name"`
	ReleaseName      string    `json:"release_name"`
	Notes            string    `json:"notes"`
	HTMLURL          string    `json:"html_url"`
	DownloadURL      string    `json:"download_url"`
	AssetName        string    `json:"asset_name"`
	PublishedAt      time.Time `json:"published_at"`
	HasUpdate        bool      `json:"has_update"`
	HasUpdatePackage bool      `json:"has_update_package"`
	CheckedAt        time.Time `json:"checked_at"`
}
