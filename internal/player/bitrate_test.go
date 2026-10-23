package player

import "testing"

func observeTimes(t *BitrateTracker, values ...int) {
	for _, v := range values {
		t.Observe(v)
	}
}

func TestBitrateHiddenUntilEnoughSamples(t *testing.T) {
	var tracker BitrateTracker

	if got := tracker.Summary(); got.Known {
		t.Fatalf("empty tracker reports %+v, want unknown", got)
	}

	// Zero values are ignored, so they cannot fill the window.
	observeTimes(&tracker, 0, 0, 0, 0, 0, 0, 0)
	if got := tracker.Summary(); got.Known {
		t.Fatalf("tracker with only zero samples reports %+v, want unknown", got)
	}

	observeTimes(&tracker, 320000, 320000, 320000, 320000, 320000)
	if got := tracker.Summary(); got.Known {
		t.Fatalf("five samples report %+v, want unknown until six arrive", got)
	}

	observeTimes(&tracker, 320000)
	got := tracker.Summary()
	if !got.Known || got.Kbps != 320 {
		t.Fatalf("summary = %+v, want known 320 kbps", got)
	}
}

func TestBitrateIgnoresStartupNoise(t *testing.T) {
	var tracker BitrateTracker

	// A track starts with garbage before the real bitrate settles.
	observeTimes(&tracker, 1, 12, 90000, 320000, 320000, 320000, 320000, 320000, 320000, 320000)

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

	observeTimes(&tracker, 128000, 320000, 192000, 256000, 96000, 320000, 160000, 224000, 288000, 128000)

	got := tracker.Summary()
	if !got.VBR {
		t.Fatalf("summary = %+v, want a variable bitrate stream", got)
	}
	if got.Kbps != 208 {
		t.Fatalf("kbps = %d, want the median 208", got.Kbps)
	}
}

func TestBitrateSlidesAndStabilises(t *testing.T) {
	var tracker BitrateTracker

	observeTimes(&tracker, 128000, 128000, 128000, 128000, 128000, 128000)
	if got := tracker.Summary().Kbps; got != 128 {
		t.Fatalf("kbps = %d, want 128", got)
	}

	// One outlier must not move the reported value.
	observeTimes(&tracker, 999000)
	if got := tracker.Summary().Kbps; got != 128 {
		t.Fatalf("kbps after one outlier = %d, want 128", got)
	}

	// A lasting change is followed, but only once most of the window moved.
	observeTimes(&tracker, 192000, 192000, 192000, 192000, 192000, 192000)
	if got := tracker.Summary().Kbps; got != 192 {
		t.Fatalf("kbps after settle = %d, want 192", got)
	}
}

func TestBitrateReset(t *testing.T) {
	var tracker BitrateTracker

	observeTimes(&tracker, 320000, 320000, 320000, 320000, 320000, 320000)
	if !tracker.Summary().Known {
		t.Fatal("tracker should be known before reset")
	}

	tracker.Reset()
	if got := tracker.Summary(); got.Known {
		t.Fatalf("summary after reset = %+v, want unknown", got)
	}
}
