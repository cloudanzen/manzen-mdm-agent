package collector

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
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

// Asks the Mac it runs on. CI sets LIVE_SCREEN_LOCK on its macOS runners, also
// as root, because no other test covers the way from root to the person.
func TestLiveScreenLock(t *testing.T) {
	if os.Getenv("LIVE_SCREEN_LOCK") == "" {
		t.Skip("set LIVE_SCREEN_LOCK=1 on a Mac with somebody signed in")
	}
	uid, ok := consoleUser()
	if !ok {
		t.Fatal("nobody is signed in at the screen")
	}
	out := outputOf(screenLockCommand(uid, os.Geteuid()))
	got := checkScreenLock()
	t.Logf("asked as uid %d for uid %d: %s, from %q", os.Geteuid(), uid, show(got), out)
	if got == nil {
		t.Error("the setting can't be read")
	}
}
