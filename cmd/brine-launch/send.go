package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// keyRe lists the keys `send --key` accepts (tmux key names).
var keyRe = regexp.MustCompile(`^(Enter|Escape|Tab|BTab|Up|Down|Left|Right|BSpace|Space|PageUp|PageDown|Home|End|C-[a-z]|[0-9A-Za-z])$`)

type keyList []string

func (k *keyList) String() string { return strings.Join(*k, ",") }
func (k *keyList) Set(v string) error {
	if !keyRe.MatchString(v) {
		return fmt.Errorf("unknown key %q", v)
	}
	*k = append(*k, v)
	return nil
}

// sendCmd pastes stdin into the CLI (as a bracketed paste when the CLI asked
// for it, so multi-line text stays one prompt), then presses keys.
func sendCmd(args []string, stdin io.Reader) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	enter := fs.Bool("enter", false, "press Enter after the text")
	var keys keyList
	fs.Var(&keys, "key", "a key to press after the text (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !hasSession() {
		return fmt.Errorf("no CLI is running")
	}
	text, err := io.ReadAll(io.LimitReader(stdin, maxSend+1))
	if err != nil {
		return err
	}
	if len(text) > maxSend {
		return fmt.Errorf("text too long (max %d bytes)", maxSend)
	}
	if len(text) > 0 {
		load := tmux("load-buffer", "-b", "brine-send", "-")
		load.Stdin = bytes.NewReader(text)
		if out, err := load.CombinedOutput(); err != nil {
			return fmt.Errorf("load-buffer: %v: %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := tmux("paste-buffer", "-p", "-d", "-b", "brine-send", "-t", session).CombinedOutput(); err != nil {
			return fmt.Errorf("paste-buffer: %v: %s", err, strings.TrimSpace(string(out)))
		}
		// CLIs treat an Enter that arrives with the paste as a newline.
		time.Sleep(250 * time.Millisecond)
	}
	if *enter {
		keys = append(keys, "Enter")
	}
	for _, k := range keys {
		if out, err := tmux("send-keys", "-t", session, k).CombinedOutput(); err != nil {
			return fmt.Errorf("send-keys: %v: %s", err, strings.TrimSpace(string(out)))
		}
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

const maxSend = 64 << 10
