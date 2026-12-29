package player

import (
	"testing"
	"time"
)

// feed pushes samples half a second apart, like the player poll does, and
// returns the summaries it observed along the way.
func feed(t *BitrateTracker, start time.Time, values ...int) []time.Time {
	var stamps []time.Time

	for i, v := range values {
		at := start.Add(time.Duration(i) * 500 * time.Millisecond)
		t.ObserveAt(v, at)
		stamps = append(stamps, at)
	}

	return stamps
}

func TestBitrateHiddenUntilEnoughSamples(t *testing.T) {
	var tracker BitrateTracker
	now := time.Now()

	if got := tracker.Summary(); got.Known {
		t.Fatalf("empty tracker reports %+v, want unknown", got)
	}

	// Zero values are ignored, so they cannot fill the window.
	feed(&tracker, now, 0, 0, 0, 0, 0, 0, 0)
	if got := tracker.Summary(); got.Known {
		t.Fatalf("tracker with only zero samples reports %+v, want unknown", got)
	}

	feed(&tracker, now, 320000)
	if got := tracker.Summary(); got.Known {
		t.Fatalf("one sample reports %+v, want unknown", got)
	}

	tracker.ObserveAt(320000, now.Add(time.Second))
	got := tracker.Summary()
	if !got.Known || got.Kbps != 320 {
		t.Fatalf("summary = %+v, want known 320 kbps after one second", got)
	}
}

func TestBitrateIgnoresStartupNoise(t *testing.T) {
	var tracker BitrateTracker

	// A track starts with garbage before the real bitrate settles.
	feed(&tracker, time.Now(), 1, 12, 90000, 320000, 320000, 320000, 320000, 320000, 320000, 320000)

	got := tracker.Summary()
	if got.Kbps != 320 {
		t.Fatalf("kbps = %d, want the steady 320", got.Kbps)
	}
	if got.VBR {
		t.Fatal("steady stream was reported as variable bitrate")
	}
}

func TestBitrateDetectsVariableStream(t *testing.T) {
	var tracker BitrateTracker

	feed(&tracker, time.Now(), 128000, 320000, 192000, 256000, 96000, 320000, 160000, 224000, 288000, 128000)

	got := tracker.Summary()
	if !got.VBR {
		t.Fatalf("summary = %+v, want a variable bitrate stream", got)
	}
	if got.Kbps != 208 {
		t.Fatalf("kbps = %d, want the median 208", got.Kbps)
	}
}

func TestBitratePublishesAtMostOncePerInterval(t *testing.T) {
	var tracker BitrateTracker
	start := time.Unix(1_700_000_000, 0)

	// Fill the window so a value is published, then keep observing a bitrate
	// that keeps changing on every poll.
	feed(&tracker, start, 320000, 320000, 320000, 320000, 320000, 320000)
	first := tracker.Summary()
	if !first.Known {
		t.Fatal("no value was published")
	}

	var changes []time.Duration
	last := first

	// Two seconds of polling at 500 ms with a wildly moving bitrate.
	for i := 1; i <= 4; i++ {
		at := start.Add(3*time.Second + time.Duration(i)*500*time.Millisecond)
		if i%2 == 0 {
			tracker.ObserveAt(96000, at)
		} else {
			tracker.ObserveAt(256000, at)
		}

		got := tracker.Summary()
		if got.Kbps != last.Kbps {
			changes = append(changes, at.Sub(start))
			last = got
		}
	}

	// At most one change per second, so two seconds allow at most two.
	if len(changes) > 2 {
		t.Fatalf("bitrate changed %d times in two seconds: %v", len(changes), changes)
	}
	for i := 1; i < len(changes); i++ {
		if changes[i]-changes[i-1] < time.Second {
			t.Fatalf("changes %v are closer than one second apart", changes)
		}
	}
}

func TestBitrateIgnoresSmallDrift(t *testing.T) {
	var tracker BitrateTracker
	start := time.Unix(1_700_000_000, 0)

	feed(&tracker, start, 320000, 320000, 320000, 320000, 320000, 320000)
	if got := tracker.Summary().Kbps; got != 320 {
		t.Fatalf("kbps = %d, want 320", got)
	}

	// A one kbit/s drift is noise, not a new value.
	tracker.ObserveAt(321000, start.Add(5*time.Second))
	if got := tracker.Summary().Kbps; got != 320 {
		t.Fatalf("small drift changed the value to %d", got)
	}

	// A real change is published once most of the window agrees.
	for i := 0; i < 10; i++ {
		tracker.ObserveAt(192000, start.Add(time.Duration(6+i)*time.Second))
	}
	if got := tracker.Summary().Kbps; got != 192 {
		t.Fatalf("kbps after settle = %d, want 192", got)
	}
}

func TestBitrateIgnoresNearZeroSamples(t *testing.T) {
	var tracker BitrateTracker
	start := time.Unix(1_700_000_000, 0)

	feed(&tracker, start, 900000, 900000, 900000, 900000, 900000, 900000)
	if got := tracker.Summary().Kbps; got != 900 {
		t.Fatalf("kbps = %d, want 900", got)
	}

	// mpv reports the bitrate of the last frames at the end of a file.
	for i := 0; i < 10; i++ {
		tracker.ObserveAt(8000, start.Add(time.Duration(5+i)*time.Second))
	}

	if got := tracker.Summary().Kbps; got != 900 {
		t.Fatalf("near-zero samples moved the value to %d, want 900", got)
	}
}

func TestBitrateResetDropsPublishedValue(t *testing.T) {
	var tracker BitrateTracker

	feed(&tracker, time.Now(), 320000, 320000, 320000, 320000, 320000, 320000)
	if !tracker.Summary().Known {
		t.Fatal("tracker should be known before reset")
	}

	tracker.Reset()
	if got := tracker.Summary(); got.Known {
		t.Fatalf("summary after reset = %+v, want unknown", got)
	}
	if len(tracker.samples) != 0 {
		t.Fatalf("samples after reset = %v, want empty", tracker.samples)
	}
}
