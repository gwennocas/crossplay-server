package server

import (
	"bufio"
	"errors"
	"io"
	"regexp"
	"strings"
)

func tailscaleIP(program string) string {
	out, err := command(program, "ip", "-4").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var loginLink = regexp.MustCompile(`https://\S+`)

// SignInTailscale waits for the sign-in to finish; openLink receives the page address.
func (s *Server) SignInTailscale(openLink func(string)) error {
	program := findTailscale()
	if program == "" {
		return errors.New("install Tailscale first")
	}
	cmd := signInCommand(program)
	reader, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { writer.CloseWithError(cmd.Wait()) }()
	lines := bufio.NewScanner(reader)
	for lines.Scan() {
		s.OnLine(lines.Text())
		if link := loginLink.FindString(lines.Text()); link != "" {
			openLink(link)
		}
	}
	if tailscaleIP(program) == "" {
		return errors.New("the Tailscale sign-in was not completed")
	}
	return nil
}
