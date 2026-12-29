package server

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newServer(t *testing.T) *Server {
	return &Server{Dir: t.TempDir(), JavaPort: "25575", BedrockPort: "19142", Memory: "2G",
		OnLine: func(l string) { t.Log(l) }, OnReady: func() {}, OnStop: func(error) {},
		OnLive: func() {}, OnHint: func(string) {}}
}

func geyserJar(t *testing.T, class string) string {
	path := filepath.Join(t.TempDir(), "geyser.jar")
	f, _ := os.Create(path)
	defer f.Close()
	z := zip.NewWriter(f)
	w, _ := z.Create("org/geysermc/mcprotocollib/protocol/codec/MinecraftCodec.class")
	w.Write([]byte(class))
	z.Close()
	return path
}

func read(s *Server, parts ...string) string {
	data, _ := os.ReadFile(s.path(parts...))
	return string(data)
}

func TestGeyserMinecraftVersion(t *testing.T) {
	if v, err := geyserMinecraftVersion(geyserJar(t, "\x01\x00\x0426.3\x01\x00\x03abc")); v != "26.3" || err != nil {
		t.Fatal(v, err)
	}
	if v, err := geyserMinecraftVersion(geyserJar(t, "\x01\x00\x0426.3\x01\x00\x0426.4\x01")); err == nil {
		t.Fatal("an ambiguous version should fail, got", v)
	}
}

func TestCorruptedDownloadIsRemoved(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("bad")) }))
	defer site.Close()
	s := newServer(t)
	if s.download(site.URL, "00", s.path("x.jar")) == nil {
		t.Fatal("should fail")
	}
	if left, _ := os.ReadDir(s.Dir); len(left) != 0 {
		t.Fatal("left files behind", left)
	}
}

func TestConfigure(t *testing.T) {
	s := newServer(t)
	if _, err := s.configure(StartOptions{}); err == nil || exists(s.path("eula.txt")) {
		t.Fatal("must not continue without the EULA")
	}
	if _, err := s.configure(StartOptions{EULA: true, Operator: "a\nstop"}); err == nil {
		t.Fatal("an invalid username should fail")
	}
	commands, err := s.configure(StartOptions{EULA: true, KeepInventory: true, Operator: "Player"})
	if err != nil || strings.Join(commands, ",") != "gamerule keep_inventory true,op Player" {
		t.Fatal(commands, err)
	}
	os.WriteFile(s.path("server.properties"), []byte("motd=mine"), 0o644)
	if commands, _ = s.configure(StartOptions{KeepInventory: true}); commands != nil || read(s, "server.properties") != "motd=mine" {
		t.Fatal("overwrote the existing settings")
	}
}

// fakeSite mimics the Geyser and Paper APIs, offering a Geyser for the given version.
func fakeSite(t *testing.T, version, channel string) {
	geyser, _ := os.ReadFile(geyserJar(t, "\x01\x00\x04"+version+"\x01"))
	files := map[string][]byte{"geyser": geyser, "floodgate": []byte("floodgate " + version), "paper": []byte("paper " + version)}
	hash := func(name string) string { h := sha256.Sum256(files[name]); return hex.EncodeToString(h[:]) }
	var site *httptest.Server
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		project := strings.Split(r.URL.Path, "/")[1]
		switch {
		case strings.HasSuffix(r.URL.Path, "/downloads/spigot"), r.URL.Path == "/paper/download":
			w.Write(files[project])
		case project != "paper":
			fmt.Fprintf(w, `{"version":"1","build":1,"downloads":{"spigot":{"sha256":"%s"}}}`, hash(project))
		case strings.HasSuffix(r.URL.Path, "/builds/latest"):
			fmt.Fprintf(w, `{"channel":"%s","downloads":{"server:default":{"url":"%s/paper/download","checksums":{"sha256":"%s"}}}}`, channel, site.URL, hash("paper"))
		default:
			fmt.Fprint(w, `{"version":{"java":{"version":{"minimum":25}}}}`)
		}
	}))
	oldGeyser, oldPaper := geyserAPI, paperAPI
	geyserAPI, paperAPI = site.URL+"/%s/", site.URL+"/paper/"
	t.Cleanup(func() { site.Close(); geyserAPI, paperAPI = oldGeyser, oldPaper })
}

func usedServer(t *testing.T) *Server {
	s := newServer(t)
	fakeSite(t, "26.3", "STABLE")
	if _, err := s.Install(false); err != nil {
		t.Fatal(err)
	}
	if exists(s.path("backups")) {
		t.Fatal("the first install needs no backup")
	}
	os.MkdirAll(s.path("world"), 0o755)
	os.MkdirAll(s.path("java"), 0o755)
	os.WriteFile(s.path("world", "level.dat"), []byte("world"), 0o644)
	os.WriteFile(s.path("java", "large"), []byte("x"), 0o644)
	os.WriteFile(s.path("server.properties"), []byte("motd=mine"), 0o644)
	return s
}

func TestUpdateBacksUpFirst(t *testing.T) {
	s := usedServer(t)
	if m, err := s.Install(false); err != nil || m != "Everything is up to date." || exists(s.path("backups")) {
		t.Fatal("nothing should change without a new version", m, err)
	}
	fakeSite(t, "26.4", "STABLE")
	m, err := s.Install(false)
	if err != nil || !strings.Contains(m, "26.4") || read(s, "paper.jar") != "paper 26.4" || s.Status().Versions.Minecraft != "26.4" {
		t.Fatal(m, err, read(s, "paper.jar"))
	}
	backups, _ := filepath.Glob(s.path("backups", "*"))
	if len(backups) != 1 {
		t.Fatal("expected one backup", backups)
	}
	z, err := zip.OpenReader(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for name, want := range map[string]string{"world/level.dat": "world", "paper.jar": "paper 26.3", "server.properties": "motd=mine"} {
		f, err := z.Open(name)
		if err != nil {
			t.Fatal(name, err)
		}
		if data, _ := io.ReadAll(f); string(data) != want {
			t.Errorf("%s in backup: %q", name, data)
		}
	}
	if _, err := z.Open("java/large"); err == nil {
		t.Error("Java should not be in the backup")
	}
}

func TestBetaNeedsApproval(t *testing.T) {
	s := usedServer(t)
	fakeSite(t, "26.4", "BETA")
	if _, err := s.Install(false); err == nil || read(s, "paper.jar") != "paper 26.3" || s.Status().Beta != "26.4" {
		t.Fatal("a beta should be offered, not installed", err)
	}
	if _, err := s.Install(true); err != nil || read(s, "paper.jar") != "paper 26.4" || s.Status().Beta != "" || len(s.backups()) != 1 {
		t.Fatal("an approved beta should be installed, with a backup", err)
	}
}

func TestFailedUpdateChangesNothing(t *testing.T) {
	s := usedServer(t)
	fakeSite(t, "26.4", "ALPHA")
	if _, err := s.Install(true); err == nil || read(s, "paper.jar") != "paper 26.3" || s.Status().Versions.Minecraft != "26.3" {
		t.Fatal("a testing version should be refused", err)
	}
	fakeSite(t, "26.4", "STABLE")
	os.WriteFile(s.path("backups"), nil, 0o644) // blocks creating the backup folder
	if _, err := s.Install(false); err == nil || read(s, "paper.jar") != "paper 26.3" {
		t.Fatal("should not update without a backup", err)
	}
	if read(s, "world", "level.dat") != "world" {
		t.Fatal("touched the world")
	}
}

func TestAppUpdate(t *testing.T) {
	digest := sha256.Sum256([]byte("new app"))
	hash := hex.EncodeToString(digest[:])
	var site *httptest.Server
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Write([]byte("new app"))
			return
		}
		fmt.Fprintf(w, `{"tag_name":"v1.10.0","assets":[{"name":"%s","digest":"sha256:%s","browser_download_url":"%s/file"}]}`, updateAsset, hash, site.URL)
	}))
	oldAPI, oldStart := releaseAPI, startUpdate
	t.Cleanup(func() { site.Close(); releaseAPI, startUpdate = oldAPI, oldStart })
	releaseAPI = site.URL
	for current, want := range map[string]string{"1.9.3": "1.10.0", "1.10.0": "", "2.0.0": ""} {
		if got, err := NewAppVersion(current); got != want || err != nil {
			t.Error(current, got, err)
		}
	}
	if _, err := NewAppVersion(""); err == nil {
		t.Error("a copy built by hand has no version to compare")
	}
	if checkAppUpdate() != nil {
		t.Skip("only the installed package updates itself on this system")
	}
	s, started := newServer(t), ""
	startUpdate = func(file string) error { started = file; return nil }
	if err := s.UpdateApp(); err != nil || started == "" || read(s, "app-update", updateAsset) != "new app" {
		t.Fatal("should download and start the installer", started, err)
	}
	started, hash = "", "00"
	if err := s.UpdateApp(); err == nil || started != "" {
		t.Fatal("a corrupted installer must not run")
	}
	s.done = make(chan struct{})
	if err := s.UpdateApp(); err == nil || !strings.Contains(err.Error(), "stop the server") {
		t.Fatal("must not update while the server is running", err)
	}
}

func TestLive(t *testing.T) {
	s := newServer(t)
	os.WriteFile(s.path("ops.json"), []byte(`[{"name":"Alex"}]`), 0o644)
	s.resetLive()
	for _, line := range []string{
		"[14:00:00 INFO]: Alex joined the game",
		"[14:00:00 INFO]: System chat: \x1b[38;5;11m.Friend joined the game\x1b[0m\r\n",
		"[14:00:00 INFO]: <.Friend> Fake joined the game",
		"[14:00:00 INFO]: [Not Secure] <.Friend> x INFO]: Fake joined the game",
		"[14:00:00 INFO]: Third joined the game",
		"[14:00:00 INFO]: Third left the game",
		"[14:00:00 INFO]: [Alex: Made .Friend a server operator]",
		"[14:00:00 INFO]: Made Alex no longer a server operator",
		"[14:00:00 INFO]: Game rule keep_inventory is currently set to false",
		"[14:00:00 INFO]: [Alex: Game rule keep_inventory is now set to true]",
		"[14:00:00 INFO]: The difficulty has been set to Peaceful",
	} {
		s.readLive(cleanLine(line))
	}
	live := s.Live()
	if got := fmt.Sprintf("%v %v %s", live.Players, live.Rules, live.Difficulty); got != "[{Alex false} {.Friend true}] map[keep_inventory:true] peaceful" {
		t.Fatal(got)
	}
	for line, want := range map[string]string{
		"[15:06:07 WARN]: [Geyser-Spigot] Friend exceeded 7 attempts to open a virtual inventory!": "Friend may be unable",
		"[14:17:56 INFO]: Disconnecting /[::1]:0: You are not whitelisted on this server!":         "whitelist off",
		"[14:00:00 INFO]: Alex joined the game":                                                    "",
		"[14:00:00 INFO]: <Alex> not whitelisted on this server":                                   "",
	} {
		if got := hintFor(line); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", line, got)
		}
	}
}

type fakeStdin struct{ strings.Builder }

func (*fakeStdin) Close() error { return nil }

func TestRulesApplyToEveryDimension(t *testing.T) {
	s := newServer(t)
	s.resetLive()
	for _, c := range []struct{ line, reply string }{
		{"Game rule keep_inventory is currently set to true", "gamerule keep_inventory true"}, // asked when starting
		{"Game rule keep_inventory is currently set to false", ""},                            // asked later, about another dimension
		{"Game rule mob_griefing is currently set to false", ""},
		{"Game rule keep_inventory is now set to false", ""}, // the console already sent it everywhere
		{"[Alex: Game rule keep_inventory is now set to true]", "gamerule keep_inventory true"},
		{"The difficulty is Easy", "difficulty easy"},
		{"The difficulty is Hard", ""},
		{"[Alex: The difficulty has been set to Peaceful]", "difficulty peaceful"},
	} {
		if _, reply := s.readLive("[14:00:00 INFO]: System chat: " + c.line); reply != c.reply {
			t.Errorf("%s: replied %q", c.line, reply)
		}
	}
	if live := s.Live(); live.Rules["keep_inventory"] != "true" || live.Difficulty != "peaceful" {
		t.Error(live)
	}
	for command, lines := range map[string]int{"/gamerule keep_inventory true": 3, "difficulty hard": 3, "gamerule keep_inventory": 1, "list": 1} {
		stdin := &fakeStdin{}
		s.stdin = stdin
		s.Send(command)
		if got := stdin.String(); strings.Count(got, "\n") != lines || strings.Contains(got, "run /") {
			t.Errorf("%s: sent %q", command, got)
		}
	}
}

func TestRestore(t *testing.T) {
	s := usedServer(t)
	if _, err := s.Backup(); err != nil {
		t.Fatal(err)
	}
	first := s.backups()[0].Name
	os.WriteFile(s.path("world", "level.dat"), []byte("newer"), 0o644)
	os.WriteFile(s.path("extra.txt"), nil, 0o644)

	if _, err := s.Restore("../" + first); err == nil {
		t.Fatal("restored a file that is not in the list")
	}
	m, err := s.Restore(first)
	if err != nil || read(s, "world", "level.dat") != "world" || exists(s.path("extra.txt")) || read(s, "java", "large") != "x" {
		t.Fatal(m, err)
	}
	if len(s.backups()) != 2 || exists(s.path("replaced")) || exists(s.path("staging")) {
		t.Fatal("expected a backup of the replaced world and no leftovers", s.backups())
	}
	if _, err := s.Restore(s.backups()[0].Name); err != nil || read(s, "world", "level.dat") != "newer" {
		t.Fatal("could not go back to the replaced world", err)
	}

	os.WriteFile(s.path("backups", "broken.zip"), []byte("not a zip"), 0o644)
	if _, err := s.Restore("broken.zip"); err == nil || read(s, "world", "level.dat") != "newer" {
		t.Fatal("a broken backup must change nothing", err)
	}
}

// If one file can't be moved, everything goes back to where it was.
func TestAutoBackup(t *testing.T) {
	s := usedServer(t)
	for _, bad := range []AutoBackup{{true, 0, 10}, {true, 60, 0}} {
		if s.SetAutoBackup(bad) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if err := s.SetAutoBackup(AutoBackup{On: true, Minutes: 90, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	if s.AutoBackupDue() {
		t.Fatal("the server is off")
	}
	s.done, s.up = make(chan struct{}), make(chan struct{})
	if s.AutoBackupDue() {
		t.Fatal("the server is still starting")
	}
	close(s.up)
	if !s.AutoBackupDue() {
		t.Fatal("the first one is due right away")
	}
	s.done = nil // from here on there is no console to talk to
	if _, err := s.Backup(); err != nil {
		t.Fatal(err)
	}
	manual := s.backups()[0].Name
	os.WriteFile(s.path("backups", "2020-01-01_00-00-00_auto.zip"), nil, 0o644)
	os.WriteFile(s.path("backups", "2020-01-02_00-00-00_auto.zip"), nil, 0o644)
	if err := s.RunAutoBackup(); err != nil {
		t.Fatal(err)
	}
	made := s.automaticBackups()
	if len(made) != 2 || made[1].Name != "2020-01-02_00-00-00_auto.zip" || !exists(s.path("backups", manual)) {
		t.Fatal("should delete only the oldest automatic one", s.backups())
	}
	s.done = make(chan struct{})
	if s.AutoBackupDue() {
		t.Fatal("one was just made")
	}
	old := time.Now().Add(-91 * time.Minute)
	os.Chtimes(s.path("backups", made[0].Name), old, old)
	if !s.AutoBackupDue() {
		t.Fatal("the interval has passed")
	}
	s.done = nil
	s.SetAutoBackup(AutoBackup{On: true, Minutes: 5, Keep: 7})
	if _, err := s.Restore(manual); err != nil || s.autoBackup().Keep != 7 {
		t.Fatal("restoring must keep the settings", err, s.autoBackup())
	}
}

func TestSwapUndoes(t *testing.T) {
	s := usedServer(t)
	dir := s.path("staging")
	os.MkdirAll(filepath.Join(dir, "java"), 0o755) // "java" stays in place, so this move fails
	os.MkdirAll(filepath.Join(dir, "a"), 0o755)
	if err := s.swap(dir); err == nil || read(s, "world", "level.dat") != "world" || read(s, "server.properties") != "motd=mine" || exists(s.path("a")) {
		t.Fatal("the files were not put back", err)
	}
}

// Installs and runs a real server on other ports. Run with CROSSPLAY_E2E=folder.
func TestEndToEnd(t *testing.T) {
	dir := os.Getenv("CROSSPLAY_E2E")
	if dir == "" {
		t.Skip("set CROSSPLAY_E2E")
	}
	s := newServer(t)
	s.Dir = dir
	ready, stopped := make(chan bool, 1), make(chan error, 1)
	s.OnReady = func() { ready <- true }
	s.OnStop = func(err error) { stopped <- err }
	if _, err := s.Install(false); err != nil {
		t.Fatal(err)
	}
	if s.Status().Java == "" {
		if err := s.InstallJava(); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Start(StartOptions{EULA: true, KeepInventory: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case err := <-stopped:
		t.Fatal("stopped before it was ready", err)
	case <-time.After(3 * time.Minute):
		t.Error("took too long to start")
	}
	if s.Start(StartOptions{}) == nil {
		t.Error("started twice")
	}
	if _, err := s.Backup(); err != nil {
		t.Error("backup while running", err)
	}
	if err := errors.Join(s.SetAutoBackup(AutoBackup{On: true, Minutes: 60, Keep: 1}), s.RunAutoBackup()); err != nil || len(s.automaticBackups()) != 1 || s.AutoBackupDue() {
		t.Error("automatic backup while running", err)
	}
	if live := s.Live(); live.Rules["keep_inventory"] != "true" || live.Rules["players_sleeping_percentage"] == "" || live.Difficulty != "normal" {
		t.Error("did not read the rules from the console", live)
	}
	s.Stop()
	if err := <-stopped; err != nil {
		t.Error("stopped with an error", err)
	}
	if _, err := s.Restore(s.backups()[0].Name); err != nil {
		t.Error("restore", err)
	}
	if err := s.Start(StartOptions{}); err != nil {
		t.Fatal("start after restoring", err)
	}
	s.Stop() // while still starting
	if err := <-stopped; err != nil {
		t.Error("stopping while starting", err)
	}
	<-ready
	if err := s.Start(StartOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case err := <-stopped:
		t.Fatal("the restored server stopped", err)
	case <-time.After(3 * time.Minute):
		t.Error("the restored server took too long to start")
	}
	s.Stop()
	<-stopped
	config := read(s, "plugins", "Geyser-Spigot", "config.yml")
	if !strings.Contains(config, "auth-type: floodgate") || !strings.Contains(config, "port: 19142") {
		t.Error("Geyser did not keep the settings")
	}
}

// Downloads a real Java. Run with CROSSPLAY_JAVA=folder.
func TestDownloadJava(t *testing.T) {
	dir := os.Getenv("CROSSPLAY_JAVA")
	if dir == "" {
		t.Skip("set CROSSPLAY_JAVA")
	}
	s := newServer(t)
	s.Dir = dir
	if err := s.downloadJava(25); err != nil {
		t.Fatal(err)
	}
	found, _ := filepath.Glob(s.path("java", "*", "bin", javaBinary))
	if len(found) != 1 || javaVersion(found[0]) != 25 {
		t.Fatal("the downloaded Java does not run", found)
	}
}
