package windowstate

import "testing"

var testLimits = Limits{MinWidth: 780, MinHeight: 520, DefaultWidth: 980, DefaultHeight: 700}

// desktop1024 is the work area of a 1024x768 screen with a 40 px taskbar.
var desktop1024 = Rect{Width: 1024, Height: 728}

func TestFitWithoutSavedGeometryCentersDefaultSize(t *testing.T) {
	got := Fit(nil, []Rect{desktop1024}, testLimits)
	want := Placement{Rect: Rect{Width: 980, Height: 700}, Centered: true}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitKeepsSavedPositionInsideWorkArea(t *testing.T) {
	saved := &Rect{X: 100, Y: 80, Width: 900, Height: 640}
	got := Fit(saved, []Rect{desktop1024}, testLimits)
	want := Placement{Rect: Rect{X: 100, Y: 80, Width: 900, Height: 640}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitPullsOffscreenWindowBack(t *testing.T) {
	saved := &Rect{X: 5000, Y: 4000, Width: 980, Height: 700}
	got := Fit(saved, []Rect{desktop1024}, testLimits)
	want := Placement{Rect: Rect{X: 44, Y: 28, Width: 980, Height: 700}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitShrinksWindowLargerThanScreen(t *testing.T) {
	saved := &Rect{X: 200, Y: 100, Width: 1400, Height: 900}
	got := Fit(saved, []Rect{desktop1024}, testLimits)
	want := Placement{Rect: Rect{X: 0, Y: 0, Width: 1024, Height: 728}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitAppliesMinimumSize(t *testing.T) {
	saved := &Rect{X: 10, Y: 10, Width: 200, Height: 200}
	got := Fit(saved, []Rect{desktop1024}, testLimits)
	want := Placement{Rect: Rect{X: 10, Y: 10, Width: 780, Height: 520}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitAcceptsScreenNarrowerThanMinimum(t *testing.T) {
	saved := &Rect{X: 10, Y: 10, Width: 900, Height: 700}
	got := Fit(saved, []Rect{{Width: 700, Height: 500}}, testLimits)
	want := Placement{Rect: Rect{Width: 700, Height: 500}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitKeepsWindowOnSecondaryScreen(t *testing.T) {
	primary := Rect{Width: 1920, Height: 1040}
	secondary := Rect{X: -1920, Y: 0, Width: 1920, Height: 1040}
	saved := &Rect{X: -1500, Y: 100, Width: 900, Height: 700}
	got := Fit(saved, []Rect{primary, secondary}, testLimits)
	want := Placement{Rect: *saved}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitFallsBackToPrimaryWhenSavedScreenIsGone(t *testing.T) {
	primary := Rect{Width: 1920, Height: 1040}
	saved := &Rect{X: -1500, Y: 100, Width: 900, Height: 700}
	got := Fit(saved, []Rect{primary}, testLimits)
	want := Placement{Rect: Rect{X: 0, Y: 100, Width: 900, Height: 700}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitChoosesScreenWithLargestOverlap(t *testing.T) {
	primary := Rect{Width: 1000, Height: 800}
	secondary := Rect{X: 1000, Y: 0, Width: 1000, Height: 800}
	// Three quarters of the window is on the secondary screen.
	saved := &Rect{X: 750, Y: 100, Width: 1000, Height: 600}
	got := Fit(saved, []Rect{primary, secondary}, testLimits)
	want := Placement{Rect: Rect{X: 1000, Y: 100, Width: 1000, Height: 600}}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitWithoutScreensKeepsSavedGeometry(t *testing.T) {
	saved := &Rect{X: 300, Y: 200, Width: 900, Height: 640}
	got := Fit(saved, nil, testLimits)
	want := Placement{Rect: *saved}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitWithoutScreensOrGeometryUsesDefaults(t *testing.T) {
	got := Fit(nil, nil, testLimits)
	want := Placement{Rect: Rect{Width: 980, Height: 700}, Centered: true}
	if got != want {
		t.Fatalf("Fit() = %+v, want %+v", got, want)
	}
}

func TestFitIgnoresDegenerateSavedGeometry(t *testing.T) {
	saved := &Rect{X: 100, Y: 100, Width: 0, Height: 0}
	got := Fit(saved, []Rect{desktop1024}, testLimits)
	if !got.Centered || got.Width != 980 || got.Height != 700 {
		t.Fatalf("Fit() = %+v, want the centred default size", got)
	}
}
