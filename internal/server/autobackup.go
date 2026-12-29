package server

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

const autoSuffix = "_auto"

// AutoBackup is kept in the backups folder, so restoring a world does not bring old settings back.
type AutoBackup struct {
	On      bool `json:"on"`
	Minutes int  `json:"minutes"`
	Keep    int  `json:"keep"`
}

func (a AutoBackup) valid() bool {
	return a.Minutes >= 5 && a.Minutes <= 60*24*30 && a.Keep >= 1 && a.Keep <= 1000
}

func (s *Server) autoBackup() AutoBackup {
	var a AutoBackup
	data, err := os.ReadFile(s.path("backups", "auto.json"))
	if err != nil || json.Unmarshal(data, &a) != nil || !a.valid() {
		return AutoBackup{Minutes: 60, Keep: 10}
	}
	return a
}

func (s *Server) SetAutoBackup(a AutoBackup) error {
	if !a.valid() {
		return errors.New("choose an interval from 5 minutes to 30 days, and from 1 to 1000 backups to keep")
	}
	if err := os.MkdirAll(s.path("backups"), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return os.WriteFile(s.path("backups", "auto.json"), data, 0o644)
}

func (s *Server) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		return false
	}
	select {
	case <-s.up:
		return true
	default:
		return false
	}
}

func (s *Server) automaticBackups() []Backup {
	var list []Backup
	for _, b := range s.backups() {
		if strings.HasSuffix(b.Name, autoSuffix+".zip") {
			list = append(list, b)
		}
	}
	return list
}

// AutoBackupDue goes by the newest automatic backup on disk, so short sessions also add up to one.
func (s *Server) AutoBackupDue() bool {
	a := s.autoBackup()
	if !a.On || !s.ready() {
		return false
	}
	made := s.automaticBackups()
	if len(made) == 0 {
		return true
	}
	info, err := os.Stat(s.path("backups", made[0].Name))
	return err == nil && time.Since(info.ModTime()) >= time.Duration(a.Minutes)*time.Minute
}

// RunAutoBackup makes one and then deletes the oldest automatic ones over the limit.
// Backups made by hand, or before an update or restore, are never deleted.
func (s *Server) RunAutoBackup() error {
	if _, err := s.makeBackup(autoSuffix); err != nil {
		return err
	}
	var err error
	made := s.automaticBackups()
	for _, old := range made[min(s.autoBackup().Keep, len(made)):] {
		err = errors.Join(err, os.Remove(s.path("backups", old.Name)))
	}
	return err
}
