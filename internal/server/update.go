package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var releaseAPI = "https://api.github.com/repos/gwennocas/crossplay-server/releases/latest" // replaced in tests

type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name   string
		Digest string
		URL    string `json:"browser_download_url"`
	}
}

func parseVersion(text string) ([]int, error) {
	v := make([]int, 3)
	_, err := fmt.Sscanf(strings.TrimPrefix(text, "v"), "%d.%d.%d", &v[0], &v[1], &v[2])
	return v, err
}

// NewAppVersion returns the version of this app on GitHub if it is newer than current, or "".
func NewAppVersion(current string) (string, error) {
	have, err := parseVersion(current)
	if err != nil {
		return "", errors.New("this copy was built by hand, so it does not update itself")
	}
	var latest release
	if err := getJSON(releaseAPI, &latest); err != nil {
		return "", err
	}
	found, err := parseVersion(latest.Tag)
	if err != nil || slices.Compare(found, have) <= 0 {
		return "", err
	}
	return strings.TrimPrefix(latest.Tag, "v"), nil
}

// UpdateApp downloads the newest version of this app and starts its installer.
// The caller must then quit: the new version opens once this one is closed.
func (s *Server) UpdateApp() error {
	if s.Running() {
		return errors.New("stop the server before updating the app")
	}
	if err := checkAppUpdate(); err != nil {
		return err
	}
	var latest release
	if err := getJSON(releaseAPI, &latest); err != nil {
		return err
	}
	for _, asset := range latest.Assets {
		if asset.Name != updateAsset {
			continue
		}
		file := s.path("app-update", asset.Name)
		if err := s.download(asset.URL, strings.TrimPrefix(asset.Digest, "sha256:"), file); err != nil {
			return err
		}
		return startUpdate(file)
	}
	return errors.New("the new version has no file for this system yet, try again later")
}
