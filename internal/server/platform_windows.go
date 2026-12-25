package server

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	javaBinary     = "java.exe"
	firewallHint   = "If Windows asks about the firewall, allow private networks."
	createNoWindow = 0x08000000
	updateAsset    = "CrossplayServer-Setup.exe"
)

// Windows' own tar opens zip files; Git's tar, which may come first in PATH, does not.
var tarBinary = filepath.Join(os.Getenv("SystemRoot"), "System32", "tar.exe")

func command(program string, args ...string) *exec.Cmd {
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd
}

func javaDirs() []string {
	// The Java that the Horizon Launcher downloads for the game also runs the server.
	dirs := []string{filepath.Join(os.Getenv("APPDATA"), "horizon-launcher", "minecraft", "runtime", "*", "windows-x64", "*")}
	for _, vendor := range []string{"Eclipse Adoptium", "Java", "Microsoft"} {
		dirs = append(dirs, filepath.Join(os.Getenv("ProgramFiles"), vendor, "*"))
	}
	return dirs
}

func checkJavaDownload(int) error { return nil }

func checkAppUpdate() error { return nil }

// The installer waits for this app to close, replaces it and opens the new one.
var startUpdate = func(file string) error { // replaced in tests
	return command(file, "/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/RELAUNCH=1").Start()
}

func findTailscale() string {
	if program, err := exec.LookPath("tailscale"); err == nil {
		return program
	}
	if program := filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"); exists(program) {
		return program
	}
	return ""
}

func signInCommand(program string) *exec.Cmd { return command(program, "up") }

// InstallTailscale opens winget in its own window, where the user accepts the terms.
func (s *Server) InstallTailscale() error {
	if _, err := exec.LookPath("winget"); err != nil {
		return errors.New("winget is missing on this Windows: install from https://tailscale.com/download")
	}
	command("cmd", "/c", "start", "Tailscale", "/wait", "winget", "install",
		"--id", "Tailscale.Tailscale", "--exact", "--source", "winget").Run()
	if findTailscale() == "" {
		return errors.New("Tailscale was not installed")
	}
	return nil
}
