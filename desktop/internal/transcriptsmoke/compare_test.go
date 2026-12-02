package transcriptsmoke

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComparePixelContract(t *testing.T) {
	options := CompareOptions{
		ChannelThreshold: 12, MaxChangedRatio: 0.0005, MaxConnectedComponent: 128,
		ViewportWidth: 100, ViewportHeight: 100,
	}
	crop := Rect{Left: 0, Top: 0, Right: 100, Bottom: 100}

	t.Run("identical", func(t *testing.T) {
		base := solidImage(100, 100)
		result, _, err := Compare(base, base, crop, nil, options)
		if err != nil || !result.Passed || result.ChangedPixels != 0 {
			t.Fatalf("unexpected result: %+v err=%v", result, err)
		}
	})

	t.Run("masked selection", func(t *testing.T) {
		base := solidImage(100, 100)
		current := solidImage(100, 100)
		paint(current, image.Rect(10, 10, 30, 30))
		result, _, err := Compare(base, current, crop, []Rect{{Left: 9, Top: 9, Right: 31, Bottom: 31}}, options)
		if err != nil || !result.Passed || result.ChangedPixels != 0 {
			t.Fatalf("masked pixels changed: %+v err=%v", result, err)
		}
	})

	t.Run("ratio", func(t *testing.T) {
		base := solidImage(100, 100)
		current := solidImage(100, 100)
		for index := range 6 {
			current.SetRGBA(index*10, index*10, color.RGBA{R: 255, A: 255})
		}
		result, _, err := Compare(base, current, crop, nil, options)
		if err != nil || result.Passed || result.ChangedRatio <= options.MaxChangedRatio {
			t.Fatalf("ratio gate did not fail: %+v err=%v", result, err)
		}
	})

	t.Run("connected component", func(t *testing.T) {
		base := solidImage(100, 100)
		current := solidImage(100, 100)
		paint(current, image.Rect(10, 10, 23, 20))
		wideRatio := options
		wideRatio.MaxChangedRatio = 1
		result, _, err := Compare(base, current, crop, nil, wideRatio)
		if err != nil || result.Passed || result.LargestComponent != 130 {
			t.Fatalf("component gate did not fail: %+v err=%v", result, err)
		}
	})
}

func solidImage(width, height int) *image.RGBA {
	value := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			value.SetRGBA(x, y, color.RGBA{R: 20, G: 30, B: 40, A: 255})
		}
	}
	return value
}

func paint(target *image.RGBA, bounds image.Rectangle) {
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			target.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
}

// TestSmokeContractLocations pins the relocated smoke contract JS paths under
// desktop/cmd/<tool>/ (tl1941) so neither the files nor the default CLI flags
// drift back to loose desktop/ root files.
func TestSmokeContractLocations(t *testing.T) {
	desktopRoot := filepath.Join("..", "..")
	cases := []struct {
		name     string
		cmdDir   string
		fileName string
	}{
		{"native", "transcript-native-smoke", "transcript_native_smoke_contract.js"},
		{"selection", "transcript-selection-smoke", "transcript_selection_smoke_contract.js"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			relTarget := filepath.ToSlash(filepath.Join("cmd", tc.cmdDir, tc.fileName))
			targetPath := filepath.Join(desktopRoot, "cmd", tc.cmdDir, tc.fileName)
			info, err := os.Stat(targetPath)
			if err != nil {
				t.Fatalf("expected smoke contract at %s: %v", targetPath, err)
			}
			if info.Size() == 0 {
				t.Fatalf("smoke contract at %s is empty", targetPath)
			}

			staleRootPath := filepath.Join(desktopRoot, tc.fileName)
			if _, err := os.Stat(staleRootPath); err == nil {
				t.Fatalf("stale root smoke contract still exists at %s", staleRootPath)
			} else if !os.IsNotExist(err) {
				t.Fatalf("stat stale root smoke contract %s: %v", staleRootPath, err)
			}

			mainPath := filepath.Join(desktopRoot, "cmd", tc.cmdDir, "main.go")
			src, err := os.ReadFile(mainPath)
			if err != nil {
				t.Fatalf("read %s: %v", mainPath, err)
			}
			wantFlag := `flag.String("script", "` + relTarget + `"`
			if !strings.Contains(string(src), wantFlag) {
				t.Fatalf("%s default -script flag does not reference %s", mainPath, relTarget)
			}
		})
	}
}
