package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type Backup struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// The server recreates these folders, or they are not part of it.
var notInBackup = map[string]bool{
	"backups": true, "staging": true, "replaced": true, "java": true, "cache": true, "libraries": true, "versions": true, "logs": true,
}

// backups lists the finished backups, newest first.
func (s *Server) backups() []Backup {
	list := []Backup{}
	files, _ := filepath.Glob(s.path("backups", "*.zip"))
	slices.Sort(files)
	slices.Reverse(files)
	for _, file := range files {
		if info, err := os.Stat(file); err == nil {
			list = append(list, Backup{filepath.Base(file), info.Size()})
		}
	}
	return list
}

// Backup copies the world, even while people play: the server holds its writes until the copy is done.
func (s *Server) Backup() (string, error) { return s.makeBackup("") }

func (s *Server) makeBackup(suffix string) (string, error) {
	s.backingUp.Lock()
	defer s.backingUp.Unlock()
	if !exists(s.path("server.properties")) {
		return "", errors.New("there is no world to back up yet")
	}
	if s.Running() {
		saved := s.nextSave()
		defer s.Send("save-on")
		if err := errors.Join(s.Send("save-off"), s.Send("save-all flush")); err != nil {
			return "", err
		}
		select {
		case <-saved:
		case <-time.After(2 * time.Minute):
			return "", errors.New("the server took too long to save the world, so no backup was made")
		}
	}
	target, err := s.backup(suffix)
	if err != nil {
		return "", err
	}
	return "Backup saved at " + target + ".", nil
}

// backup saves the world, settings and programs, so everything can be rolled back together.
func (s *Server) backup(suffix string) (string, error) {
	s.OnLine("Backing up the world...")
	if err := os.MkdirAll(s.path("backups"), 0o755); err != nil {
		return "", err
	}
	name := func() string { return s.path("backups", time.Now().Format("2006-01-02_15-04-05")+suffix+".zip") }
	target := name()
	for exists(target) { // never overwrite a backup made in the same second
		time.Sleep(100 * time.Millisecond)
		target = name()
	}
	partial := target + ".partial"
	file, err := os.Create(partial)
	if err != nil {
		return "", err
	}
	defer os.Remove(partial)
	z := zip.NewWriter(file)
	err = filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a temporary file the running server already removed
		}
		if err != nil {
			return err
		}
		name, err := filepath.Rel(s.Dir, path)
		if err != nil {
			return err
		}
		if d.IsDir() && notInBackup[name] {
			return filepath.SkipDir
		}
		// session.lock: the running server keeps it locked, and creates it again when missing.
		if !d.Type().IsRegular() || d.Name() == "session.lock" {
			return nil
		}
		source, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer source.Close()
		w, err := z.Create(filepath.ToSlash(name))
		if err != nil {
			return err
		}
		_, err = io.Copy(w, source)
		return err
	})
	if err = errors.Join(err, z.Close(), file.Close()); err != nil {
		return "", err
	}
	return target, os.Rename(partial, target)
}

// Restore replaces the world, settings and programs with a backup, after backing up the current ones.
func (s *Server) Restore(name string) (string, error) {
	if s.Running() {
		return "", errors.New("stop the server before restoring a backup")
	}
	if !slices.ContainsFunc(s.backups(), func(b Backup) bool { return b.Name == name }) {
		return "", errors.New("this backup no longer exists")
	}
	staging := s.path("staging")
	if err := os.RemoveAll(staging); err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	s.OnLine("Extracting " + name + "...")
	if err := extract(s.path("backups", name), staging); err != nil {
		return "", fmt.Errorf("the backup could not be read, so nothing was changed: %w", err)
	}
	message := "Backup " + name + " restored."
	if exists(s.path("server.properties")) {
		current, err := s.backup("")
		if err != nil {
			return "", fmt.Errorf("the current world could not be backed up, so nothing was changed: %w", err)
		}
		message += " What you had before is at " + current + "."
	}
	return message, s.swap(staging)
}

func extract(file, dir string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	return os.CopyFS(dir, z)
}

// swap puts the contents of dir in place of the current files, or undoes everything if one can't be moved.
func (s *Server) swap(dir string) error {
	replaced := s.path("replaced")
	if err := errors.Join(os.RemoveAll(replaced), os.MkdirAll(replaced, 0o755)); err != nil {
		return err
	}
	current, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	restored, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var moves [][2]string
	for _, e := range current {
		if !notInBackup[e.Name()] {
			moves = append(moves, [2]string{s.path(e.Name()), filepath.Join(replaced, e.Name())})
		}
	}
	for _, e := range restored {
		moves = append(moves, [2]string{filepath.Join(dir, e.Name()), s.path(e.Name())})
	}
	for i, m := range moves {
		if err := os.Rename(m[0], m[1]); err != nil {
			for _, done := range slices.Backward(moves[:i]) {
				err = errors.Join(err, os.Rename(done[1], done[0]))
			}
			return fmt.Errorf("a file is in use, so the backup was not restored: %w", err)
		}
	}
	os.RemoveAll(replaced)
	return nil
}
