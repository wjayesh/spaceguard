package menubar

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wjayesh/spaceguard/internal/config"
)

//go:embed app/main.m Info.plist.tmpl
var embeddedFS embed.FS

const (
	MenubarLabel = "dev.spaceguard.menubar"
	AppName      = "SpaceGuardMenu.app"
)

func AppPath() string {
	return filepath.Join(config.StateDir(), AppName)
}

func PlistPath() string {
	return filepath.Join(config.HomeDir(), "Library", "LaunchAgents", MenubarLabel+".plist")
}

type MenubarStatus struct {
	AppInstalled   bool   `json:"app_installed"`
	PlistInstalled bool   `json:"plist_installed"`
	Running        bool   `json:"running"`
	AppPath        string `json:"app_path"`
	PlistPath      string `json:"plist_path"`
}

func Status() MenubarStatus {
	_, errApp := os.Stat(filepath.Join(AppPath(), "Contents", "MacOS", "SpaceGuardMenu"))
	_, errPlist := os.Stat(PlistPath())
	running := exec.Command("pgrep", "-x", "SpaceGuardMenu").Run() == nil
	return MenubarStatus{
		AppInstalled:   errApp == nil,
		PlistInstalled: errPlist == nil,
		Running:        running,
		AppPath:        AppPath(),
		PlistPath:      PlistPath(),
	}
}

func Install(apply bool, version string) ([]string, error) {
	if version == "" {
		version = "0.1.0"
	}
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	bin, _ = filepath.EvalSymlinks(bin)

	var actions []string
	if !apply {
		actions = append(actions,
			fmt.Sprintf("Would compile embedded native macOS menu bar app via clang -> %s", AppPath()),
			fmt.Sprintf("Would ad-hoc sign %s and point it at %s", AppPath(), bin),
			fmt.Sprintf("Would install and load %s (auto-start at login)", PlistPath()),
			"Re-run with --apply to compile, install, and launch.",
		)
		return actions, nil
	}

	if _, err := exec.LookPath("clang"); err != nil {
		return nil, fmt.Errorf("clang not found — run `xcode-select --install` first")
	}

	tmpDir, err := os.MkdirTemp("", "spaceguard-menubar-build-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	mainM, err := embeddedFS.ReadFile("app/main.m")
	if err != nil {
		return nil, err
	}
	srcPath := filepath.Join(tmpDir, "main.m")
	if err := os.WriteFile(srcPath, mainM, 0o644); err != nil {
		return nil, err
	}

	outBin := filepath.Join(tmpDir, "SpaceGuardMenu")
	cmd := exec.Command("clang", "-O2", "-fobjc-arc", "-framework", "Cocoa", srcPath, "-o", outBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("clang compile failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	actions = append(actions, "Compiled SpaceGuardMenu pure AppKit binary via clang (zero WebKit)")

	uid := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", uid, PlistPath()).Run()
	_ = exec.Command("pkill", "-x", "SpaceGuardMenu").Run()

	appRoot := AppPath()
	macOSDir := filepath.Join(appRoot, "Contents", "MacOS")
	if err := os.RemoveAll(appRoot); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		return nil, err
	}

	binBytes, err := os.ReadFile(outBin)
	if err != nil {
		return nil, err
	}
	finalBin := filepath.Join(macOSDir, "SpaceGuardMenu")
	if err := os.WriteFile(finalBin, binBytes, 0o755); err != nil {
		return nil, err
	}

	tmplBytes, err := embeddedFS.ReadFile("Info.plist.tmpl")
	if err != nil {
		return nil, err
	}
	infoPlist := strings.ReplaceAll(string(tmplBytes), "{{SPACEGUARD_BIN}}", bin)
	infoPlist = strings.ReplaceAll(infoPlist, "{{SPACEGUARD_VERSION}}", version)
	if err := os.WriteFile(filepath.Join(appRoot, "Contents", "Info.plist"), []byte(infoPlist), 0o644); err != nil {
		return nil, err
	}

	if out, err := exec.Command("codesign", "--force", "-s", "-", appRoot).CombinedOutput(); err != nil {
		actions = append(actions, fmt.Sprintf("Warning: codesign failed (%s)", strings.TrimSpace(string(out))))
	} else {
		actions = append(actions, fmt.Sprintf("Assembled & signed %s", appRoot))
	}

	logDir := filepath.Join(config.StateDir(), "logs")
	_ = os.MkdirAll(logDir, 0o755)
	_ = os.MkdirAll(filepath.Dir(PlistPath()), 0o755)
	launchPlist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>StandardOutPath</key>
  <string>%s/menubar.out.log</string>
  <key>StandardErrorPath</key>
  <string>%s/menubar.err.log</string>
</dict>
</plist>
`, MenubarLabel, finalBin, logDir, logDir)

	if err := os.WriteFile(PlistPath(), []byte(launchPlist), 0o644); err != nil {
		return nil, err
	}
	if out, err := exec.Command("launchctl", "bootstrap", uid, PlistPath()).CombinedOutput(); err != nil {
		actions = append(actions, fmt.Sprintf("Wrote %s (launchctl warning: %s)", PlistPath(), strings.TrimSpace(string(out))))
	} else {
		actions = append(actions, fmt.Sprintf("Loaded %s (SpaceGuardMenu is now running in your menu bar)", PlistPath()))
	}
	return actions, nil
}

func Uninstall() ([]string, error) {
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", uid, PlistPath()).Run()
	_ = exec.Command("pkill", "-x", "SpaceGuardMenu").Run()
	var actions []string
	if err := os.Remove(PlistPath()); err == nil {
		actions = append(actions, "Removed "+PlistPath())
	}
	if err := os.RemoveAll(AppPath()); err == nil {
		actions = append(actions, "Removed "+AppPath())
	}
	if len(actions) == 0 {
		actions = append(actions, "SpaceGuardMenu was not installed.")
	}
	return actions, nil
}
