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

// ScreenLockLimit is how long a Mac may wait before it asks for the password.
const ScreenLockLimit = 15 * time.Minute

// Accounts of people start here. Below are root, which owns the console while
// nobody is signed in, and the accounts of macOS itself.
const firstPersonUID = 501

var screenLockDelay = regexp.MustCompile(`(?i)screenLock delay is (\d+) seconds`)

// Screen lock — sysadminctl knows how long this Mac waits for the password. The
// setting belongs to the person who uses the Mac, but the agent runs as root,
// so it has to ask as that person. Nil means unknown: nobody is signed in, or
// the setting can't be read.
func checkScreenLock() *bool {
	uid, ok := consoleUser()
	if !ok {
		return nil
	}
	return readScreenLock(outputOf(screenLockCommand(uid, os.Geteuid())))
}

// consoleUser returns the person who is signed in at the screen.
func consoleUser() (int, bool) {
	uid, err := strconv.Atoi(run("/usr/bin/stat", "-f", "%u", "/dev/console"))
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
// there. A command that hangs must not stop the check-ins.
func outputOf(command []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, command[0], command[1:]...).CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

// readScreenLock understands the answers of sysadminctl:
//
//	screenLock is off
//	screenLock delay is immediate
//	screenLock delay is 300 seconds
func readScreenLock(answer string) *bool {
	var locks bool
	lower := strings.ToLower(answer)
	if match := screenLockDelay.FindStringSubmatch(answer); match != nil {
		seconds, err := strconv.Atoi(match[1])
		if err != nil {
			return nil
		}
		locks = time.Duration(seconds)*time.Second <= ScreenLockLimit
	} else if strings.Contains(lower, "screenlock delay is immediate") {
		locks = true
	} else if !strings.Contains(lower, "screenlock is off") {
		return nil
	}
	return &locks
}
