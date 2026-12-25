package server

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
)

const javaAPI = "https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=%s&image_type=jre&os=%s&vendor=eclipse"

var javaNumber = regexp.MustCompile(`^\w+ (\d+)`)

func javaVersion(java string) int {
	out, err := command(java, "--version").Output() // Java 8 does not know --version and counts as 0
	if err != nil {
		return 0
	}
	m := javaNumber.FindSubmatch(out)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(string(m[1]))
	return n
}

// findJava remembers its answer: asking each Java for its version is most of the time Status takes.
func (s *Server) findJava(minimum int) string {
	s.javaMu.Lock()
	defer s.javaMu.Unlock()
	if s.javaMinimum != minimum || !exists(s.java) {
		s.java, s.javaMinimum = s.searchJava(minimum), minimum
	}
	return s.java
}

func (s *Server) searchJava(minimum int) string {
	candidates, _ := filepath.Glob(s.path("java", "*", "bin", javaBinary))
	if java, err := exec.LookPath("java"); err == nil {
		candidates = append(candidates, java)
	}
	for _, pattern := range javaDirs() {
		found, _ := filepath.Glob(filepath.Join(pattern, "bin", javaBinary))
		candidates = append(candidates, found...)
	}
	for _, java := range candidates {
		if javaVersion(java) >= minimum {
			return java
		}
	}
	return ""
}

// InstallJava downloads a Java used only by this server, leaving the system one alone.
func (s *Server) InstallJava() error {
	minimum := s.Status().Versions.Java
	if minimum == 0 {
		return errors.New("install the server first")
	}
	if err := checkJavaDownload(minimum); err != nil {
		return err
	}
	return s.downloadJava(minimum)
}

func (s *Server) downloadJava(minimum int) error {
	arch := map[string]string{"amd64": "x64", "arm64": "aarch64"}[runtime.GOARCH]
	var assets []struct {
		Binary struct {
			Package struct{ Link, Checksum, Name string }
		}
	}
	if err := getJSON(fmt.Sprintf(javaAPI, minimum, arch, runtime.GOOS), &assets); err != nil {
		return err
	}
	if len(assets) == 0 {
		return fmt.Errorf("there is no Java %d for this computer", minimum)
	}
	pkg := assets[0].Binary.Package
	archive := s.path(pkg.Name)
	if err := s.download(pkg.Link, pkg.Checksum, archive); err != nil {
		return err
	}
	defer os.Remove(archive)
	target := s.path("java")
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if out, err := command(tarBinary, "-xf", archive, "-C", target).CombinedOutput(); err != nil {
		return fmt.Errorf("could not unpack Java: %s", out)
	}
	if s.findJava(minimum) == "" {
		return errors.New("the downloaded Java does not run on this computer")
	}
	return nil
}
