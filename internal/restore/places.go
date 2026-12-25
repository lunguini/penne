package restore

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
)

// Place is where the user put a floating window inside Penne's, and how it
// is divided: its top left and size in columns and lines, and its first
// part's share, and Replace, whether its replace field is open. It is the
// user's, whatever workspace is open.
type Place struct {
	X, Y, W, H float64 `json:",omitempty"`
	Share      float64 `json:",omitempty"`
	Replace    bool    `json:",omitempty"`
}

// PlacesFile is the file in dir that keeps them, by the window's name.
func PlacesFile(dir string) string { return filepath.Join(dir, "places.json") }

// LoadPlace is where window name was put; the zero Place when that is not
// known, or is no place at all.
func LoadPlace(dir, name string) Place {
	p := readPlaces(dir)[name]
	for _, v := range []float64{p.X, p.Y, p.W, p.H} {
		if v < 0 || v > maxCells || math.IsNaN(v) {
			p.X, p.Y, p.W, p.H = 0, 0, 0, 0
		}
	}
	if p.Share < 0 || p.Share > 1 {
		p.Share = 0
	}
	return p
}

// SavePlace keeps p as window name's, the others' as they are.
func SavePlace(dir, name string, p Place) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return withLock(dir, func() error {
		all := readPlaces(dir)
		if all == nil {
			all = map[string]Place{}
		}
		all[name] = p
		return writeJSON(PlacesFile(dir), all)
	})
}

// readPlaces is the file's places; none when it is missing or damaged,
// which costs a window's place and nothing else.
func readPlaces(dir string) map[string]Place {
	var all map[string]Place
	if data, err := os.ReadFile(PlacesFile(dir)); err == nil {
		if json.Unmarshal(data, &all) != nil {
			return nil
		}
	}
	return all
}
