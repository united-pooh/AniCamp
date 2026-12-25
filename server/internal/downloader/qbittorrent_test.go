package downloader

import "testing"

func TestMapQBitState(t *testing.T) {
	for state, want := range map[string]Status{
		"downloading": StatusDownloading,
		"forcedDL":    StatusDownloading,
		"stalledDL":   StatusDownloading,
		"metaDL":      StatusDownloading,
		"uploading":   StatusCompleted,
		"stalledUP":   StatusCompleted,
		"pausedDL":    StatusPaused,
		"stoppedDL":   StatusPaused,
		"error":       StatusFailed,
		"unknown":     StatusWaiting,
	} {
		if got := mapQBitState(state); got != want {
			t.Errorf("%s → %s, want %s", state, got, want)
		}
	}
}
