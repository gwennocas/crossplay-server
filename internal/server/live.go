package server

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Live is what the console says is happening in the world right now.
type Live struct {
	Players    []Player          `json:"players"`
	Rules      map[string]string `json:"rules"`
	Difficulty string            `json:"difficulty"`
}

type Player struct {
	Name     string `json:"name"`
	Operator bool   `json:"operator"`
}

// The answers to these fill in Live when the server starts, and are then set in every dimension (see Send).
var liveQueries = []string{
	"gamerule keep_inventory", "gamerule immediate_respawn", "gamerule players_sleeping_percentage", "difficulty",
}

// Console messages start like this, with the player's name in brackets if they ran the command in the game.
// Chat has "<name>" there instead, so players can't fake these messages.
const fromServer = `^\[[^\]]*INFO\]: (?:System chat: )?(\[[^\]:]+: )?`

var (
	chatLine       = regexp.MustCompile(`^\[[^\]]*\]: (?:\[Not Secure\] )?<`)
	joinLeaveLine  = regexp.MustCompile(fromServer + `(\.?\w{1,16}) (joined|left) the game$`)
	operatorLine   = regexp.MustCompile(fromServer + `Made (\S+) (a|no longer a) server operator`)
	ruleLine       = regexp.MustCompile(fromServer + `Game rule (\S+) is (currently|now) set to ([^\s\]]+)`)
	difficultyLine = regexp.MustCompile(fromServer + `The difficulty (is|has been set to) (\w+)`)
	savedLine      = regexp.MustCompile(fromServer + `Saved the game`)
)

// Problems the console reports in its own words, and what to do about them. $1 is the player.
var hints = []struct {
	line *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`not white-?listed on this server`), "Someone was turned away because the whitelist is on. To let everyone in, send this in the console: whitelist off"},
	{regexp.MustCompile(`Outdated Geyser proxy`), "A Bedrock player has a newer Minecraft than this server knows. Stop the server and click Update."},
	{regexp.MustCompile(`Outdated Bedrock client`), "A Bedrock player has an old Minecraft. Ask them to update the game."},
	{regexp.MustCompile(`Failed to verify username|invalid session`), "Minecraft could not confirm a Java player's account. Ask them to restart their launcher and sign in again."},
	{regexp.MustCompile(`(\S+) was kicked due to keepalive timeout`), "$1 lost the connection. Ask them to check their internet and Tailscale, then join again."},
	{regexp.MustCompile(`(\S+) exceeded \d+ attempts to open a virtual inventory`), "$1 may be unable to open chests or their inventory. Leaving and joining again usually fixes it."},
	{regexp.MustCompile(`Can't keep up!`), "This computer is too slow for the server right now. Try closing other programs."},
}

func hintFor(line string) string {
	if chatLine.MatchString(line) {
		return ""
	}
	for _, h := range hints {
		if m := h.line.FindStringSubmatchIndex(line); m != nil {
			return string(h.line.ExpandString(nil, h.text, line, m))
		}
	}
	return ""
}

func (s *Server) resetLive() {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	s.online, s.operators, s.rules, s.difficulty = nil, map[string]bool{}, map[string]string{}, ""
	var saved []struct{ Name string }
	data, _ := os.ReadFile(s.path("ops.json"))
	json.Unmarshal(data, &saved)
	for _, p := range saved {
		s.operators[p.Name] = true
	}
}

// readLive updates Live from a console line. It tells whether anything changed, and which command to send in reply:
// a rule that a player changes only applies to the dimension they are in, so it has to be repeated for the others.
func (s *Server) readLive(line string) (changed bool, reply string) {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	if m := joinLeaveLine.FindStringSubmatch(line); m != nil {
		s.online = slices.DeleteFunc(s.online, func(name string) bool { return name == m[2] })
		if m[3] == "joined" {
			s.online = append(s.online, m[2])
		}
	} else if m := operatorLine.FindStringSubmatch(line); m != nil {
		s.operators[m[2]] = m[3] == "a"
	} else if m := ruleLine.FindStringSubmatch(line); m != nil {
		rule, answer, value := m[2], m[3] == "currently", m[4]
		if answer && (s.rules[rule] != "" || !slices.Contains(liveQueries, "gamerule "+rule)) {
			return false, "" // someone asked for it in the console
		}
		s.rules[rule] = value
		if answer || m[1] != "" {
			reply = "gamerule " + rule + " " + value
		}
	} else if m := difficultyLine.FindStringSubmatch(line); m != nil {
		answer, value := m[2] == "is", strings.ToLower(m[3])
		if answer && s.difficulty != "" {
			return false, ""
		}
		s.difficulty = value
		if answer || m[1] != "" {
			reply = "difficulty " + value
		}
	} else {
		if s.saved != nil && savedLine.MatchString(line) {
			close(s.saved)
			s.saved = nil
		}
		return false, ""
	}
	return true, reply
}

func (s *Server) Live() Live {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	live := Live{Players: []Player{}, Rules: map[string]string{}, Difficulty: s.difficulty}
	for _, name := range s.online {
		live.Players = append(live.Players, Player{name, s.operators[name]})
	}
	for rule, value := range s.rules {
		live.Rules[rule] = value
	}
	return live
}

// nextSave returns a channel that closes when the server says it saved the world.
func (s *Server) nextSave() <-chan struct{} {
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	s.saved = make(chan struct{})
	return s.saved
}
