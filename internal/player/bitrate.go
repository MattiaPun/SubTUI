package player

import (
	"math"
	"sort"
	"time"
)

const (
	// bitrateWindow is the number of instantaneous samples kept, which covers
	// bitrateWindow*poll interval of playback. mpv is polled twice a second.
	bitrateWindow = 20
	// bitrateMinSamples is the number of samples needed before a bitrate is
	// reported. Demuxers report the bitrate of the frame they just read, so the
	// first values of a track are missing or far off. Two samples are one second
	// of playback, which is the first moment the number means anything.
	bitrateMinSamples = 2
	// bitratePublishInterval is the shortest time between two changes of the
	// displayed value. Polling is faster than the demuxer settles, and updating
	// the screen on every poll makes the number flicker.
	bitratePublishInterval = time.Second
	// bitratePublishChange is the relative change that counts as a new value.
	// Smaller drifts are not worth redrawing the number for.
	bitratePublishChange = 0.05
	// bitrateVBRChange is the relative difference between two neighbouring
	// samples that counts as a change.
	bitrateVBRChange = 0.05
	// bitrateVBRPairs is the share of neighbouring samples that must change for
	// a stream to be reported as variable bitrate. A few changes at track start
	// are not enough, while a genuinely variable stream changes constantly.
	bitrateVBRPairs = 0.6
)

// BitrateSummary is a stabilised description of the stream bitrate.
type BitrateSummary struct {
	Kbps  int  // Median bitrate rounded to kbit/s.
	VBR   bool // The stream appears to use a variable bitrate.
	Known bool // Enough samples were collected to show a value.
}

// BitrateTracker smooths the instantaneous bitrate reported by mpv.
//
// A single reading is the bitrate of the frame the demuxer last read, which is
// zero before decoding starts and jumps around for variable bitrate streams.
// The tracker keeps a short window of samples and reports their median, so the
// value shown on screen is stable and only appears once it means something.
//
// On top of the median, the published value changes at most once per
// bitratePublishInterval and only when it actually moved, so the player never
// redraws a number that is just noise.
type BitrateTracker struct {
	samples     []int
	published   BitrateSummary
	publishedAt time.Time
}

// Reset drops all samples, for example when the track changes.
func (t *BitrateTracker) Reset() {
	t.samples = t.samples[:0]
	t.published = BitrateSummary{}
	t.publishedAt = time.Time{}
}

// Observe adds one instantaneous bitrate sample in bits per second. Zero and
// negative values mean mpv does not know the bitrate yet and are ignored.
func (t *BitrateTracker) Observe(bitsPerSecond int) {
	t.ObserveAt(bitsPerSecond, time.Now())
}

// ObserveAt is Observe with an explicit timestamp, used by tests and by callers
// that want the published value to follow their own clock.
func (t *BitrateTracker) ObserveAt(bitsPerSecond int, now time.Time) {
	if bitsPerSecond <= 0 {
		return
	}

	// A stream does not lose an order of magnitude of bitrate within one track.
	// Values like that come from the last frames at the end of a file, and
	// would drag the median towards zero.
	if t.published.Known && bitsPerSecond*10 < t.published.Kbps*1000 {
		return
	}

	if len(t.samples) < bitrateWindow {
		t.samples = append(t.samples, bitsPerSecond)
	} else {
		copy(t.samples, t.samples[1:])
		t.samples[len(t.samples)-1] = bitsPerSecond
	}

	if len(t.samples) < bitrateMinSamples {
		return
	}

	summary := BitrateSummary{
		Kbps:  medianKbps(t.samples),
		VBR:   hasVariableBitrate(t.samples),
		Known: true,
	}
	if summary.Kbps <= 0 {
		summary.Known = false
		return
	}

	// rate limit
	if t.published.Known && now.Sub(t.publishedAt) < bitratePublishInterval {
		return
	}

	// hysteresis
	if t.published.Known && !changedEnough(summary.Kbps, t.published.Kbps) {
		return
	}

	t.published = summary
	t.publishedAt = now
}

// Summary returns the last published value.
func (t BitrateTracker) Summary() BitrateSummary {
	return t.published
}

// changedEnough reports whether a new bitrate is worth redrawing.
func changedEnough(current int, published int) bool {
	if published <= 0 {
		return true
	}

	delta := math.Abs(float64(current - published))
	return delta >= math.Max(1, float64(published)*bitratePublishChange)
}

// medianKbps returns the median of the samples in kbit/s.
func medianKbps(samples []int) int {
	sorted := make([]int, len(samples))
	copy(sorted, samples)
	sort.Ints(sorted)

	median := sorted[len(sorted)/2]
	if len(sorted)%2 == 0 {
		median = (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
	}

	return int(math.Round(float64(median) / 1000))
}

// hasVariableBitrate reports whether the bitrate keeps moving between samples.
// The first samples of a track jump from missing to real values, so comparing
// neighbours and counting changes ignores that warm-up better than comparing
// the extremes of the whole window.
func hasVariableBitrate(samples []int) bool {
	if len(samples) < 2 {
		return false
	}

	changed := 0
	pairs := len(samples) - 1

	for i := 1; i < len(samples); i++ {
		previous := samples[i-1]
		current := samples[i]
		largest := max(previous, current)

		if largest > 0 && float64(abs(current-previous))/float64(largest) > bitrateVBRChange {
			changed++
		}
	}

	return float64(changed)/float64(pairs) >= bitrateVBRPairs
}

func abs(v int) int {
	if v < 0 {
		return -v
	}

	return v
}
