package collector

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The answers of sysadminctl on macOS 14.8.5, with its time stamp.
func answer(text string) string {
	return "2026-12-29 22:20:00.000 sysadminctl[501:1234] " + text + "\n"
}

func TestReadScreenLock(t *testing.T) {
	pass, fail := true, false
	for name, test := range map[string]struct {
		answer string
		want   *bool
	}{
		"immediately":        {answer("screenLock delay is immediate"), &pass},
		"after 5 minutes":    {answer("screenLock delay is 300 seconds"), &pass},
		"after 15 minutes":   {answer("screenLock delay is 900 seconds"), &pass},
		"a second too late":  {answer("screenLock delay is 901 seconds"), &fail},
		"after 1 hour":       {answer("screenLock delay is 3600 seconds"), &fail},
		"never":              {answer("screenLock is off"), &fail},
		"state not known":    {answer("Unknown state for screenLock (x)"), nil},
		"no answer":          {"", nil},
		"number is too long": {answer("screenLock delay is 99999999999999999999 seconds"), nil},
		// A long time that turned into a short one when it was multiplied.
		"after 585 years":       {answer("screenLock delay is 18446744074 seconds"), &fail},
		"without a time stamp":  {"screenLock delay is 300 seconds\n", &pass},
		"only the beginning":    {answer("screenLock delay is immediately unavailable"), nil},
		"off, or not":           {answer("screenLock is offline"), nil},
		"a unit nobody knows":   {answer("screenLock delay is 5 minutes"), nil},
		"more after the number": {answer("screenLock delay is 300 seconds or never"), nil},
		"a negative number":     {answer("screenLock delay is -1 seconds"), nil},
		"text before it":        {"error: screenLock is off", nil},
		"two answers":           {answer("screenLock delay is 300 seconds") + answer("screenLock is off"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := readScreenLock(test.answer); !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %s, want %s", show(got), show(test.want))
			}
		})
	}
}

func show(value *bool) string {
	if value == nil {
		return "unknown"
	}
	if *value {
		return "pass"
	}
	return "fail"
}

// The daemon runs as root, but the setting belongs to the signed-in person.
func TestScreenLockIsReadAsTheSignedInPerson(t *testing.T) {
	got := strings.Join(screenLockCommand(501, 0), " ")
	want := "/bin/launchctl asuser 501 /usr/bin/sudo -n -u #501 /usr/sbin/sysadminctl -screenLock status"
	if got != want {
		t.Errorf("as root: got %q, want %q", got, want)
	}
	got = strings.Join(screenLockCommand(501, 501), " ")
	if want = "/usr/sbin/sysadminctl -screenLock status"; got != want {
		t.Errorf("as the person: got %q, want %q", got, want)
	}
}

// The server reads a missing field as unknown. It refuses null.
func TestUnknownScreenLockIsLeftOut(t *testing.T) {
	fail := false
	for want, value := range map[string]*bool{"": nil, `"screenLockEnabled":false`: &fail} {
		data, err := json.Marshal(Posture{ScreenLock: value})
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(string(data), "screenLockEnabled"); has != (value != nil) || !strings.Contains(string(data), want) {
			t.Errorf("%s: got %s", show(value), data)
		}
	}
}

// A command that hangs, or leaves a child that keeps its output open, must not
// hold up the check-in.
func TestLookupEndsInTime(t *testing.T) {
	const limit = 300 * time.Millisecond
	for name, script := range map[string]string{
		"the command hangs":              "echo $$ > %s; exec sleep 30",
		"its child hangs":                "sleep 30 & echo $! > %s; wait",
		"it ends, but its child goes on": "sleep 30 & echo $! > %s; echo answer",
		"it fails, but its child does":   "sleep 30 & echo $! > %s; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "pid")
			start := time.Now()
			out := outputOf(limit, []string{"/bin/sh", "-c", fmt.Sprintf(script, file)})
			if took := time.Since(start); took > limit+3*time.Second {
				t.Errorf("took %s", took)
			}
			if out != "" {
				t.Errorf("got %q from a command that did not end", out)
			}
			written, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			// It is gone, not waiting in the background until the next check-in.
			child := []string{"/bin/kill", "-0", strings.TrimSpace(string(written))}
			for i := 0; exec.Command(child[0], child[1:]...).Run() == nil; i++ {
				if i == 20 {
					t.Fatal("the child still runs")
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
	if out := outputOf(time.Minute, []string{"/bin/sh", "-c", "echo to stderr >&2"}); out != "to stderr\n" {
		t.Errorf("a normal answer: got %q", out)
	}
}

// Asks the Mac it runs on. CI sets LIVE_SCREEN_LOCK on its macOS runners, also
// as root, because no other test covers the way from root to the person.
func TestLiveScreenLock(t *testing.T) {
	if os.Getenv("LIVE_SCREEN_LOCK") == "" {
		t.Skip("set LIVE_SCREEN_LOCK=1 on a Mac with somebody signed in")
	}
	uid, ok := consoleUser()
	if !ok {
		// The agent is right to say unknown then. There is nothing to compare.
		t.Skip("nobody is signed in at the screen")
	}
	out := outputOf(lookupLimit, screenLockCommand(uid, os.Geteuid()))
	got := checkScreenLock()
	t.Logf("asked as uid %d for uid %d: %s, from %q", os.Geteuid(), uid, show(got), out)
	if got == nil {
		t.Error("the setting can't be read")
	}
}
