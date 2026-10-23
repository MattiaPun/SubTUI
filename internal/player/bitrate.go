package player

import (
	"math"
	"sort"
)

const (
	// bitrateWindow is the number of instantaneous samples kept, which covers
	// bitrateWindow*poll interval of playback. mpv is polled twice a second.
	bitrateWindow = 10
	// bitrateMinSamples is the number of samples needed before a bitrate is
	// reported. Demuxers report the bitrate of the frame they just read, so the
	// first values of a track are missing or far off.
	bitrateMinSamples = 6
	// bitrateVBRSpread is the relative difference between two neighbouring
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
type BitrateTracker struct {
	samples []int
}

// Reset drops all samples, for example when the track changes.
func (t *BitrateTracker) Reset() {
	t.samples = t.samples[:0]
}

// Observe adds one instantaneous bitrate sample in bits per second. Zero and
// negative values mean mpv does not know the bitrate yet and are ignored.
func (t *BitrateTracker) Observe(bitsPerSecond int) {
	if bitsPerSecond <= 0 {
		return
	}

	if len(t.samples) < bitrateWindow {
		t.samples = append(t.samples, bitsPerSecond)
		return
	}

	copy(t.samples, t.samples[1:])
	t.samples[len(t.samples)-1] = bitsPerSecond
}

// Summary returns the median bitrate and whether the stream looks variable.
func (t BitrateTracker) Summary() BitrateSummary {
	if len(t.samples) < bitrateMinSamples {
		return BitrateSummary{}
	}

	sorted := make([]int, len(t.samples))
	copy(sorted, t.samples)
	sort.Ints(sorted)

	median := sorted[len(sorted)/2]
	if len(sorted)%2 == 0 {
		median = (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
	}
	if median <= 0 {
		return BitrateSummary{}
	}

	return BitrateSummary{
		Kbps:  int(math.Round(float64(median) / 1000)),
		VBR:   hasVariableBitrate(t.samples),
		Known: true,
	}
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
