package server

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var ( // replaced in tests
	geyserAPI = "https://download.geysermc.org/v2/projects/%s/versions/"
	paperAPI  = "https://fill.papermc.io/v3/projects/paper/versions/"
)

var httpClient = &http.Client{Timeout: 30 * time.Minute}

func get(url string) (io.ReadCloser, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "crossplay-server/1.0")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the download site: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("the site answered %s for %s", res.Status, url)
	}
	return res.Body, nil
}

func getJSON(url string, target any) error {
	body, err := get(url)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(body).Decode(target)
}

func (s *Server) download(url, hash, target string) error {
	s.OnLine("Downloading " + filepath.Base(target) + "...")
	body, err := get(url)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	partial := target + ".partial"
	file, err := os.Create(partial)
	if err != nil {
		return err
	}
	defer os.Remove(partial)
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(file, sum), body)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), hash) {
		return fmt.Errorf("%s arrived corrupted, try again", filepath.Base(target))
	}
	return os.Rename(partial, target)
}

func hasHash(path, hash string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, file)
	return err == nil && strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), hash)
}

func (s *Server) hasFiles() bool {
	return exists(s.path("paper.jar")) && exists(s.path("plugins", "Geyser-Spigot.jar")) &&
		exists(s.path("plugins", "floodgate-spigot.jar"))
}

// stage downloads the file into "staging" if it changed, and returns the path of the newest copy.
func (s *Server) stage(url, hash, name string) (string, error) {
	current, staged := s.path(name), s.path("staging", name)
	if hasHash(current, hash) {
		return current, nil
	}
	if hasHash(staged, hash) {
		return staged, nil
	}
	return staged, s.download(url, hash, staged)
}

func (s *Server) stagePlugin(project, name string) (string, error) {
	var build struct {
		Version   string
		Build     int
		Downloads map[string]struct{ Sha256 string }
	}
	api := fmt.Sprintf(geyserAPI, project)
	if err := getJSON(api+"latest/builds/latest", &build); err != nil {
		return "", err
	}
	url := fmt.Sprintf("%s%s/builds/%d/downloads/spigot", api, build.Version, build.Build)
	return s.stage(url, build.Downloads["spigot"].Sha256, name)
}

// Install installs or updates Paper, Geyser and Floodgate. Everything is downloaded on the side and,
// if the server was already used, backed up before the swap: an upgraded world cannot be downgraded.
// A used server only moves to a Minecraft version whose Paper is in beta if acceptBeta is set, and never to an alpha.
func (s *Server) Install(acceptBeta bool) (string, error) {
	if s.Running() {
		return "", errors.New("stop the server before updating")
	}
	s.setBeta("")
	before := s.Status()
	// Floodgate downloads next to the others. Paper has to wait for Geyser, which says the version.
	var floodgate string
	var floodgateErr error
	var pending sync.WaitGroup
	pending.Go(func() {
		floodgate, floodgateErr = s.stagePlugin("floodgate", filepath.Join("plugins", "floodgate-spigot.jar"))
	})
	defer pending.Wait() // a failed install must not leave a download running behind the next one
	geyser, err := s.stagePlugin("geyser", filepath.Join("plugins", "Geyser-Spigot.jar"))
	if err != nil {
		return "", err
	}
	version, err := geyserMinecraftVersion(geyser)
	if err != nil {
		return "", err
	}
	var build struct {
		Channel   string
		Downloads map[string]struct {
			URL       string
			Checksums struct{ Sha256 string }
		}
	}
	if err := getJSON(paperAPI+version+"/builds/latest", &build); err != nil {
		return "", err
	}
	if build.Channel != "STABLE" {
		beta := build.Channel == "BETA"
		if !before.FirstRun && version != before.Versions.Minecraft && !(beta && acceptBeta) {
			if beta {
				s.setBeta(version)
				return "", fmt.Errorf("the server for Minecraft %s is still in beta. Nothing was changed: wait for the final version, or see Requirements to update anyway", version)
			}
			return "", fmt.Errorf("the server for Minecraft %s is still in testing. Nothing was changed, try again in a few days", version)
		}
		s.OnLine("WARNING: Paper " + version + " is still in testing. Back up your world.")
	}
	pkg := build.Downloads["server:default"]
	paper, err := s.stage(pkg.URL, pkg.Checksums.Sha256, "paper.jar")
	if err != nil {
		return "", err
	}
	var requirements struct {
		Version struct {
			Java struct{ Version struct{ Minimum int } }
		}
	}
	if err := getJSON(paperAPI+version, &requirements); err != nil {
		return "", err
	}
	if pending.Wait(); floodgateErr != nil {
		return "", floodgateErr
	}

	var changed []string
	for _, path := range []string{geyser, floodgate, paper} {
		if name, err := filepath.Rel(s.path("staging"), path); err == nil && filepath.IsLocal(name) {
			changed = append(changed, name)
		}
	}
	message := "Server installed."
	if len(changed) == 0 {
		message = "Everything is up to date."
	} else if !before.FirstRun {
		backup, err := s.backup("")
		if err != nil {
			return "", fmt.Errorf("the backup failed, so nothing was updated: %w", err)
		}
		message = "Updated. The backup is at " + backup + "."
		if version != before.Versions.Minecraft {
			message += " Java players now need Minecraft " + version + "."
		}
	}
	for _, name := range changed {
		if err := os.MkdirAll(filepath.Dir(s.path(name)), 0o755); err != nil {
			return "", err
		}
		if err := os.Rename(s.path("staging", name), s.path(name)); err != nil {
			return "", fmt.Errorf("the update stopped halfway, click again to finish it: %w", err)
		}
	}
	os.RemoveAll(s.path("staging"))
	data, err := json.Marshal(Versions{version, requirements.Version.Java.Version.Minimum})
	if err != nil {
		return "", err
	}
	return message, os.WriteFile(s.path("versions.json"), data, 0o644)
}

// A string in a .class file is byte 1, a 2-byte length, then the text.
var versionInClass = regexp.MustCompile(`\x01\x00([\x04-\x0a])(\d+\.\d+(?:\.\d+)?)`)

// geyserMinecraftVersion reads which Java version this Geyser speaks: the server must match it.
func geyserMinecraftVersion(jar string) (string, error) {
	z, err := zip.OpenReader(jar)
	if err != nil {
		return "", err
	}
	defer z.Close()
	class, err := z.Open("org/geysermc/mcprotocollib/protocol/codec/MinecraftCodec.class")
	if err != nil {
		return "", errors.New("this Geyser build has a new format, so this app needs an update")
	}
	defer class.Close()
	data, err := io.ReadAll(class)
	if err != nil {
		return "", err
	}
	found := map[string]bool{}
	version := ""
	for _, m := range versionInClass.FindAllSubmatch(data, -1) {
		if len(m[2]) == int(m[1][0]) {
			version = string(m[2])
			found[version] = true
		}
	}
	if len(found) != 1 {
		return "", errors.New("could not tell which Minecraft version this Geyser build supports")
	}
	return version, nil
}
