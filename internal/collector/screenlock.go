package collector

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ScreenLockLimitSeconds is how long a Mac may wait before it asks for the
// password: 15 minutes.
const ScreenLockLimitSeconds = 900

// Accounts of people start here. Below are root, which owns the console while
// nobody is signed in, and the accounts of macOS itself.
const firstPersonUID = 501

// lookupLimit is how long one question to macOS may take. A command that hangs
// must not stop the check-ins.
const lookupLimit = 10 * time.Second

// The whole answer of sysadminctl, with the time stamp that macOS puts before
// it. It has no other answers than these three; the number may be any.
var screenLockAnswer = regexp.MustCompile(
	`^(?:\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+ sysadminctl\[\d+:[0-9a-f]+\] )?` +
		`screenLock (?:is (off)|delay is (immediate)|delay is (\d+) seconds)$`)

// Screen lock — sysadminctl knows how long this Mac waits for the password. The
// setting belongs to the person who uses the Mac, but the agent runs as root,
// so it has to ask as that person. Nil means unknown: nobody is signed in, or
// the setting can't be read.
func checkScreenLock() *bool {
	uid, ok := consoleUser()
	if !ok {
		return nil
	}
	return readScreenLock(outputOf(lookupLimit, screenLockCommand(uid, os.Geteuid())))
}

// consoleUser returns the person who is signed in at the screen.
func consoleUser() (int, bool) {
	owner := outputOf(lookupLimit, []string{"/usr/bin/stat", "-f", "%u", "/dev/console"})
	uid, err := strconv.Atoi(strings.TrimSpace(owner))
	return uid, err == nil && uid >= firstPersonUID
}

func screenLockCommand(person, self int) []string {
	status := []string{"/usr/sbin/sysadminctl", "-screenLock", "status"}
	if person == self {
		return status
	}
	uid := strconv.Itoa(person)
	// asuser enters the session of the person, sudo takes their identity.
	return append([]string{"/bin/launchctl", "asuser", uid, "/usr/bin/sudo", "-n", "-u", "#" + uid}, status...)
}

// outputOf also returns what the command writes to stderr: sysadminctl answers
// there. The limit also holds for a child that goes on after the command and
// keeps its output open. Then there is no answer, and the child is stopped.
func outputOf(limit time.Duration, command []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.WaitDelay = time.Second
	stopWithChildren(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if cmd.Process != nil {
			_ = cmd.Cancel()
		}
		return ""
	}
	return string(out)
}

// readScreenLock understands the complete answers of sysadminctl and nothing
// else. What it doesn't know is unknown: a guess could be a wrong pass.
func readScreenLock(answer string) *bool {
	match := screenLockAnswer.FindStringSubmatch(strings.TrimSpace(answer))
	if match == nil {
		return nil
	}
	locks := match[2] != ""
	if match[3] != "" {
		seconds, err := strconv.ParseInt(match[3], 10, 64)
		if err != nil {
			return nil
		}
		locks = seconds <= ScreenLockLimitSeconds
	}
	return &locks
}
