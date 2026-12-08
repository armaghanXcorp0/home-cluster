package storage

import "time"

const (
	MaxShares = 32
	MaxEntriesPerDirectory = 500
	MaxDownloadBytes int64 = 1 << 30
)

type Share struct {
	ID string `json:"id"`
	Name string `json:"name"`
	AddedAtUTC time.Time `json:"added_at_utc"`
	Available bool `json:"available"`
}

type Entry struct {
	Name string `json:"name"`
	RelativePath string `json:"relative_path"`
	IsDirectory bool `json:"is_directory"`
	SizeBytes int64 `json:"size_bytes"`
	ModifiedAtUTC time.Time `json:"modified_at_utc"`
}
