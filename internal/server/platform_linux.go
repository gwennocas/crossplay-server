package server

import (
	"errors"
	"fmt"
	"os/exec"
)

const (
	javaBinary   = "java"
	tarBinary    = "tar"
	firewallHint = "If you use a firewall, allow the Tailscale network. With ufw: sudo ufw allow in on tailscale0"
)

func command(program string, args ...string) *exec.Cmd { return exec.Command(program, args...) }

func javaDirs() []string { return []string{"/usr/lib/jvm/*", "/opt/java/*"} }

func isNixOS() bool { return exists("/etc/NIXOS") }

func checkJavaDownload(minimum int) error {
	if isNixOS() {
		return fmt.Errorf("on NixOS, add pkgs.jdk%d to environment.systemPackages, run nixos-rebuild switch and reopen this app", minimum)
	}
	return nil
}

func findTailscale() string {
	program, _ := exec.LookPath("tailscale")
	return program
}

// pkexec shows the system password prompt.
func signInCommand(program string) *exec.Cmd { return command("pkexec", program, "up") }

func (s *Server) InstallTailscale() error {
	if isNixOS() {
		return errors.New(`on NixOS, set services.tailscale.enable = true and networking.firewall.trustedInterfaces = [ "tailscale0" ], run nixos-rebuild switch and reopen this app`)
	}
	out, err := command("pkexec", "sh", "-c", "curl -fsSL https://tailscale.com/install.sh | sh").CombinedOutput()
	s.OnLine(string(out))
	if err != nil || findTailscale() == "" {
		return errors.New("the install failed. In a terminal, run: curl -fsSL https://tailscale.com/install.sh | sh")
	}
	return nil
}
