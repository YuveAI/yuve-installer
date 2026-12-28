package installer

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Download telemetry phases of one install run, in forward order.
const (
	downloadEnd = 80 // the download phase maps onto 0..80%
)

func stageRank(stage string) int {
	switch stage {
	case StageDownloading:
		return 1
	case StageChecking:
		return 2
	case StageInstalling:
		return 3
	case StageSettingUp:
		return 4
	}
	return 0
}

// tracker turns raw progress events of one install or update run into a
// strictly monotonic stream: the percent never decreases and the phase never
// moves back from Installing (or later) to Downloading.
type tracker struct {
	mu      sync.Mutex
	out     Emit
	last    Progress
	seen    bool
	now     func() time.Time
	speed   float64
	sampled time.Time
	sampleB int64
	haveSpd bool
}

func newTracker(out Emit) *tracker {
	return &tracker{out: out, now: time.Now}
}

func (t *tracker) emit(p Progress) {
	if t == nil || t.out == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !p.Done && p.Stage == StageDownloading && p.Speed < 0 {
		p.Speed = t.sample(p.Downloaded)
	}
	if !p.Done && p.Stage == StageDownloading && p.Detail == "" {
		p.Detail = FormatDownloadDetail(p.Downloaded, p.Total, p.Speed)
	}
	if p.Speed < 0 {
		p.Speed = 0
	}
	if !p.Done && t.seen {
		if stageRank(p.Stage) > 0 && stageRank(t.last.Stage) > stageRank(p.Stage) {
			p.Stage = t.last.Stage
			if p.Stage != StageDownloading {
				p.Downloaded, p.Total, p.Speed = 0, 0, 0
				p.Detail = t.last.Detail
			}
		}
		if p.Percent < t.last.Percent {
			p.Percent = t.last.Percent
		}
		// Keep the telemetry moving forward while the phase is held.
		if p.Stage == StageDownloading && t.last.Stage == StageDownloading && p.Downloaded < t.last.Downloaded {
			p.Downloaded = t.last.Downloaded
			if t.last.Detail != "" {
				p.Detail = t.last.Detail
				p.Total = t.last.Total
			}
		}
	}
	if p.Percent > 100 {
		p.Percent = 100
	}
	if !p.Done {
		t.last = p
		t.seen = true
	}
	t.out(p)
}

// sample updates the smoothed (EMA) download speed. Caller holds t.mu.
func (t *tracker) sample(done int64) float64 {
	now := t.now()
	if t.sampled.IsZero() {
		t.sampled, t.sampleB = now, done
		return t.speed
	}
	if dt := now.Sub(t.sampled).Seconds(); dt >= 0.25 {
		inst := float64(done-t.sampleB) / dt
		if inst < 0 {
			inst = 0
		}
		if !t.haveSpd {
			t.speed, t.haveSpd = inst, true
		} else {
			t.speed = 0.3*inst + 0.7*t.speed
		}
		t.sampled, t.sampleB = now, done
	}
	return t.speed
}

// FormatBytes formats a byte count with one decimal for KB and larger units.
func FormatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	switch {
	case n >= unit*unit*unit:
		return fmt.Sprintf("%.1f GB", float64(n)/(unit*unit*unit))
	case n >= unit*unit:
		return fmt.Sprintf("%.1f MB", float64(n)/(unit*unit))
	case n >= unit:
		return fmt.Sprintf("%.1f KB", float64(n)/unit)
	}
	return fmt.Sprintf("%d B", n)
}

// FormatSpeed formats a transfer rate in bytes per second.
func FormatSpeed(bps float64) string {
	if bps <= 0 {
		return ""
	}
	return FormatBytes(int64(bps)) + "/s"
}

// FormatDownloadDetail renders "112.4 MB / 71.3 MB left · 14.2 MB/s".
// When the total is unknown it renders "42.1 MB · 8.5 MB/s".
func FormatDownloadDetail(done, total int64, bps float64) string {
	var parts []string
	if total > 0 {
		left := total - done
		if left < 0 {
			left = 0
		}
		parts = append(parts, FormatBytes(done)+" / "+FormatBytes(left)+" left")
	} else if done > 0 {
		parts = append(parts, FormatBytes(done))
	}
	if s := FormatSpeed(bps); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}
