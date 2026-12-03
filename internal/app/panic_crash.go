package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/lunguini/flatte"
)

const crashLogRetention = 5

const (
	crashReportButton = iota
	crashShowLogButton
)

// ConfigureCrashOutput adds a private crash log beside the caught-panic logs.
// The runtime duplicates the descriptor, so the file can be closed here.
func ConfigureCrashOutput() error {
	dir, err := defaultDeps().panicLogDir()
	if err != nil {
		return err
	}
	if dir == "" {
		return errors.New("no log directory")
	}
	return configureCrashOutput(dir, time.Now())
}

func configureCrashOutput(dir string, now time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var file *os.File
	var logPath string
	for i := 0; i < 10; i++ {
		name := "crash-" + now.Format("20060102-150405.000") + ".log"
		if i > 0 {
			name = fmt.Sprintf("crash-%s-%d.log", now.Format("20060102-150405.000"), i)
		}
		logPath = filepath.Join(dir, name)
		var err error
		file, err = os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if file == nil {
		return errors.New("could not create a unique crash log")
	}
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		_ = file.Close()
		_ = os.Remove(logPath)
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	pruneCrashLogs(dir, crashLogRetention, logPath)
	return nil
}

// pruneCrashLogs keeps the newest keep crash logs. Every launch creates one
// (current) before anything crashes, so earlier runs' empty logs go first:
// otherwise clean launches would push out a crash not yet offered.
func pruneCrashLogs(dir string, keep int, current string) {
	keep = max(0, keep)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var paths []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !crashLogName(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if info, err := entry.Info(); err == nil && info.Size() == 0 && path != current {
			_ = os.Remove(path)
			continue
		}
		paths = append(paths, path)
	}
	for _, old := range paths[:max(0, len(paths)-keep)] {
		_ = os.Remove(old)
		_ = os.Remove(old + ".offered")
	}
}

func crashLogName(name string) bool {
	return strings.HasPrefix(name, "crash-") && strings.HasSuffix(name, ".log")
}

func newestUnofferedCrash(dir string) (string, []byte, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, false
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		info, err := entry.Info()
		if err != nil || !entry.Type().IsRegular() || !crashLogName(entry.Name()) || info.Size() == 0 {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if _, err := os.Stat(path + ".offered"); err == nil {
			continue
		}
		contents, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(contents)) == "" {
			continue
		}
		return path, contents, true
	}
	return "", nil, false
}

// markCrashOffered reserves this crash report before its alert is shown, so
// dismissing it or quitting from the alert does not offer it again.
func markCrashOffered(path string) bool {
	f, err := os.OpenFile(path+".offered", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return false
	}
	if err != nil {
		return true // still offer it when the marker cannot be written
	}
	_ = f.Close()
	return true
}

func (s *State) offerPreviousCrash(fx flatte.Effects[State]) {
	dir, err := s.deps.panicLogDir()
	if err != nil || dir == "" {
		return
	}
	path, contents, ok := newestUnofferedCrash(dir)
	if !ok || !markCrashOffered(path) {
		return
	}
	home, _ := s.deps.homeDir()
	info := crashReportInfo(contents, home)
	flatte.Alert(fx, "crash.previous", flatte.AlertDialog{
		Title:   "Penne quit unexpectedly last time",
		Message: "Penne saved a crash log. You can review it and choose whether to share a report; nothing is sent until you submit it on GitHub.",
		Buttons: []string{"Report on GitHub", "Show Log", "Dismiss"},
	}, func(s *State, button int, err error) {
		if err != nil {
			_ = os.Remove(path + ".offered")
			return
		}
		switch button {
		case crashReportButton:
			s.openCrashReport(info, path, fx)
		case crashShowLogButton:
			s.revealOnDisk(path, fx)
		}
	})
}
