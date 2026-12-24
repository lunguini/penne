package app

// The settings file and the extension packs are the app's: one read at
// startup (a window opening later takes what another read), one watch of
// the file (the first window's), and a change, made in Penne or on disk,
// reaches every window as it lands. Each window keeps its own layers (its
// workspace's settings) over the file's.

// settingsPeer is another window's settings once it has read the file
// (nil: none has).
func (s *State) settingsPeer() *settingsState {
	for _, w := range s.shared().each() {
		if w.s != s && w.s.settings.loaded && w.s.settings.path == s.settings.path {
			return &w.s.settings
		}
	}
	return nil
}

// watchesSettings reports whether this window is the one that looks at
// the settings file for changes: the one in front, else the first open one.
func (s *State) watchesSettings() bool {
	ws := s.windowsNow()
	for _, w := range ws {
		if !w.s.looks.behind {
			return w.s == s
		}
	}
	return len(ws) == 0 || ws[0].s == s
}

// settingsElsewhere gives the other windows the settings file as this one
// just read or wrote it. A window writing its own change takes the file
// when that write lands.
func (s *State) settingsElsewhere(r settingsRead) {
	for _, w := range s.shared().each() {
		st := &w.s.settings
		if w.s == s || !st.loaded || st.saves > 0 || st.path != s.settings.path || st.stamp == r.stamp {
			continue
		}
		w.s.settingsFileChanged(r, w.fx)
	}
}

// packsPeer is another window's extension packs once it has read them
// (nil: none has).
func (s *State) packsPeer() *extensionsState {
	for _, w := range s.shared().each() {
		if w.s != s && w.s.settings.exts.loaded {
			return &w.s.settings.exts
		}
	}
	return nil
}
