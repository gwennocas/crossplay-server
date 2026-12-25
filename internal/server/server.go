// Package server installs, configures, updates and runs a Paper server with Geyser and Floodgate.
package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Dir         string
	JavaPort    string
	BedrockPort string
	Memory      string
	OnLine      func(string)
	OnReady     func()
	OnStop      func(error)
	OnLive      func()       // Live changed
	OnHint      func(string) // advice about a problem in the console

	mu    sync.Mutex
	stdin io.WriteCloser
	done  chan struct{}
	up    chan struct{} // closed once the server accepts commands
	beta  string        // Minecraft version that Install refused because its Paper is in beta

	liveMu     sync.Mutex
	online     []string
	operators  map[string]bool
	rules      map[string]string
	difficulty string
	saved      chan struct{}
}

// Versions is saved at install time so the server can start without internet access.
type Versions struct {
	Minecraft string `json:"minecraft"`
	Java      int    `json:"java"`
}

type Status struct {
	Dir                string   `json:"dir"`
	Installed          bool     `json:"installed"`
	Versions           Versions `json:"versions"`
	Java               string   `json:"java"`
	TailscaleInstalled bool     `json:"tailscaleInstalled"`
	IP                 string   `json:"ip"`
	EULA               bool     `json:"eula"`
	FirstRun           bool     `json:"firstRun"`
	Running            bool     `json:"running"`
	JavaPort           string   `json:"javaPort"`
	Invite             string   `json:"invite"`
	FirewallHint       string   `json:"firewallHint"`
	Backups            []Backup `json:"backups"`
	Beta               string   `json:"beta"` // offered with a warning
}

type StartOptions struct {
	EULA             bool   `json:"eula"`
	KeepInventory    bool   `json:"keepInventory"`
	ImmediateRespawn bool   `json:"immediateRespawn"`
	Operator         string `json:"operator"`
}

func (s *Server) path(parts ...string) string {
	return filepath.Join(append([]string{s.Dir}, parts...)...)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s *Server) setBeta(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beta = version
}

func (s *Server) Status() Status {
	st := Status{
		Dir: s.Dir, JavaPort: s.JavaPort, FirewallHint: firewallHint,
		EULA: s.eulaAccepted(), FirstRun: !exists(s.path("server.properties")), Running: s.Running(),
		Backups: s.backups(),
	}
	s.mu.Lock()
	st.Beta = s.beta
	s.mu.Unlock()
	data, err := os.ReadFile(s.path("versions.json"))
	st.Installed = err == nil && json.Unmarshal(data, &st.Versions) == nil && s.hasFiles()
	if st.Installed {
		st.Java = s.findJava(st.Versions.Java)
	}
	if program := findTailscale(); program != "" {
		st.TailscaleInstalled = true
		st.IP = tailscaleIP(program)
	}
	if st.Installed && st.IP != "" {
		st.Invite = s.invite(st.IP, st.Versions.Minecraft)
	}
	return st
}

func (s *Server) invite(ip, version string) string {
	return fmt.Sprintf(`HOW TO JOIN THE SERVER

1. Install Tailscale (https://tailscale.com/download), join the network of the person who invited you, and keep it on while you play. It does not work on consoles.
2. Turn off any other VPN: it blocks the connection.
3. Join from Minecraft:
   Java: version %[2]s, address %[1]s:%[3]s
   Bedrock/mobile: address %[1]s, port %[4]s

Can't join from Java on Windows? Run this in PowerShell on YOUR computer:
   Test-NetConnection %[1]s -Port %[3]s
If TcpTestSucceeded is False, the cause is another VPN, an antivirus, or Tailscale being off.
`, ip, version, s.JavaPort, s.BedrockPort)
}

func (s *Server) eulaAccepted() bool {
	data, _ := os.ReadFile(s.path("eula.txt"))
	return strings.Contains(string(data), "eula=true")
}

var validName = regexp.MustCompile(`^\w{3,16}$`)

// configure writes the first-run settings and returns the commands to send once the server is ready.
func (s *Server) configure(o StartOptions) ([]string, error) {
	if o.Operator != "" && !validName.MatchString(o.Operator) {
		return nil, errors.New("a Java username has 3 to 16 letters, numbers or underscores")
	}
	if !s.eulaAccepted() {
		if !o.EULA {
			return nil, errors.New("you need to accept the Minecraft EULA")
		}
		if err := os.WriteFile(s.path("eula.txt"), []byte("eula=true\n"), 0o644); err != nil {
			return nil, err
		}
	}
	if geyser := s.path("plugins", "Geyser-Spigot", "config.yml"); !exists(geyser) {
		if err := os.MkdirAll(filepath.Dir(geyser), 0o755); err != nil {
			return nil, err
		}
		config := "bedrock:\n  port: " + s.BedrockPort + "\njava:\n  auth-type: floodgate\n"
		if err := os.WriteFile(geyser, []byte(config), 0o644); err != nil {
			return nil, err
		}
	}
	properties := s.path("server.properties")
	if exists(properties) {
		return nil, nil
	}
	var commands []string
	if o.KeepInventory {
		commands = append(commands, "gamerule keep_inventory true")
	}
	if o.ImmediateRespawn {
		commands = append(commands, "gamerule immediate_respawn true")
	}
	if o.Operator != "" {
		commands = append(commands, "op "+o.Operator)
	}
	// white-list: on by default, which rejects everyone.
	// enforce-secure-profile: Bedrock players have no signed chat.
	text := "motd=Crossplay Server\nserver-port=" + s.JavaPort + "\nmax-players=10\ndifficulty=normal\n" +
		"online-mode=true\nwhite-list=false\nenforce-secure-profile=false\n"
	return commands, os.WriteFile(properties, []byte(text), 0o644)
}

func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done != nil
}

func (s *Server) Start(o StartOptions) error {
	st := s.Status()
	if !st.Installed || st.Java == "" {
		return errors.New("install the server and Java first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil {
		return errors.New("the server is already running")
	}
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+s.JavaPort, time.Second); err == nil {
		c.Close()
		return fmt.Errorf("port %s is in use: another server is running on this computer", s.JavaPort)
	}
	commands, err := s.configure(o)
	if err != nil {
		return err
	}
	cmd := command(st.Java, "-Xmx"+s.Memory, "-Dstdin.encoding=UTF-8", "-Dstdout.encoding=UTF-8",
		"-Dstderr.encoding=UTF-8", "-Dterminal.jline=false", "-jar", "paper.jar", "--nogui")
	cmd.Dir = s.Dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	s.resetLive()
	s.stdin, s.done, s.up = stdin, make(chan struct{}), make(chan struct{})
	go s.watch(cmd, stdout, commands, s.up)
	return nil
}

var colorCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// cleanLine removes the colors: Paper sends them even when the output is not a terminal.
func cleanLine(line string) string {
	return strings.TrimRight(colorCode.ReplaceAllString(line, ""), "\r\n")
}

func (s *Server) watch(cmd *exec.Cmd, stdout io.Reader, commands []string, up chan struct{}) {
	reader := bufio.NewReader(stdout)
	started := false
	for {
		line, err := reader.ReadString('\n')
		if line = cleanLine(line); line != "" {
			s.OnLine(line)
			changed, reply := s.readLive(line)
			if reply != "" {
				s.Send(reply)
			}
			if changed {
				s.OnLive()
			}
			if hint := hintFor(line); hint != "" {
				s.OnHint(hint)
			}
		}
		if !started && strings.Contains(line, "For help, type") {
			started = true
			for _, c := range append(commands, liveQueries...) {
				s.Send(c)
			}
			close(up)
			s.OnReady()
		}
		if err != nil {
			break
		}
	}
	err := cmd.Wait()
	s.mu.Lock()
	close(s.done)
	s.done, s.stdin = nil, nil
	s.mu.Unlock()
	s.OnStop(err)
}

var worldSetting = regexp.MustCompile(`^/?((?:gamerule \S+|difficulty) \S+)$`)

// Send types a command into the server console. Paper keeps separate rules and difficulty for each dimension,
// but people expect one setting for the whole world, so those are sent to all of them.
func (s *Server) Send(text string) error {
	text = strings.TrimSpace(text)
	if m := worldSetting.FindStringSubmatch(text); m != nil {
		text = "execute in minecraft:overworld run " + m[1] +
			"\nexecute in minecraft:the_nether run " + m[1] +
			"\nexecute in minecraft:the_end run " + m[1]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin == nil {
		return errors.New("the server is not running")
	}
	_, err := io.WriteString(s.stdin, text+"\n")
	return err
}

// Stop asks the server to save the world and waits for it to exit.
func (s *Server) Stop() {
	s.mu.Lock()
	done, up := s.done, s.up
	s.mu.Unlock()
	if done == nil {
		return
	}
	select { // Paper loses a "stop" that arrives while it is still starting
	case <-up:
	case <-done:
		return
	}
	s.Send("stop")
	<-done
}
