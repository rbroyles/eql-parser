package main

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// dataDir is the folder settings are kept in (config, enemies, loadouts).
// Empty means the current folder, which is what the tests use.
var dataDir string

// settingsFiles are the files kept in dataDir.
var settingsFiles = []string{"config.json", "enemies.json", "loadouts.json", "benchmarks.json"}

// dataPath is where the settings file name lives.
func dataPath(name string) string {
	if dataDir == "" {
		return name
	}
	return filepath.Join(dataDir, name)
}

// setUpDataDir picks the per-user settings folder (or override), creates it,
// and copies in settings from older versions that kept them in the folder
// the app was started from, or next to the program.
//
//	Windows: %AppData%\eql-dps   (C:\Users\<name>\AppData\Roaming\eql-dps)
//	Linux:   ~/.config/eql-dps
//	macOS:   ~/Library/Application Support/eql-dps
func setUpDataDir(override string) error {
	dir := override
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("can't find a folder for settings: %w", err)
		}
		dir = filepath.Join(base, "eql-dps")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("can't create the settings folder %s: %w", dir, err)
	}
	dataDir = dir

	var oldDirs []string
	if wd, err := os.Getwd(); err == nil {
		oldDirs = append(oldDirs, wd)
	}
	if exe, err := os.Executable(); err == nil {
		oldDirs = append(oldDirs, filepath.Dir(exe))
	}
	for _, name := range settingsFiles {
		dest := filepath.Join(dir, name)
		if _, err := os.Stat(dest); err == nil {
			continue // already there
		}
		for _, old := range oldDirs {
			src := filepath.Join(old, name)
			if sameFile(src, dest) {
				continue
			}
			if err := copyFile(src, dest); err == nil {
				slog.Info("Moved settings file to the settings folder", "file", name, "from", old, "to", dir)
				break
			}
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dest)
		return err
	}
	return out.Close()
}

// openBrowser opens url in the default browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // don't leave a zombie process behind
	return nil
}

// fail reports a problem that stops the app. On Windows the window closes
// as soon as the program ends, so wait for Enter first so it can be read.
func fail(msg string, args ...any) {
	slog.Error(msg, args...)
	if runtime.GOOS == "windows" {
		fmt.Print("\nPress Enter to close this window...")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(1)
}
