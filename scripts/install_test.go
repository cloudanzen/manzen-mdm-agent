// Package scripts tests install.sh. The tests never run the script itself, only
// a copy that writes to a temporary folder, with stand-ins for the commands that
// download or change the system. So they are safe on a Mac that has the agent.
package scripts

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const agentFile = "manzen-agent-darwin-arm64"

// The new agent of the test only writes down how it was called.
const newAgent = "#!/bin/sh\necho \"agent $*\" >> \"$CALLS\"\n"

type machine struct {
	t                         *testing.T
	dir, agent, plist, served string
	shell                     string
}

func newMachine(t *testing.T) *machine {
	dir := t.TempDir()
	m := &machine{t, dir, filepath.Join(dir, "bin", "manzen-agent"), filepath.Join(dir, "agent.plist"), filepath.Join(dir, "served"), "bash"}
	for _, folder := range []string{"bin", "served", "stubs"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	copied := string(script)
	for from, to := range map[string]string{
		`INSTALL_PATH="/usr/local/bin/manzen-agent"`:                 `INSTALL_PATH="` + m.agent + `"`,
		`PLIST_PATH="/Library/LaunchDaemons/com.manzen.agent.plist"`: `PLIST_PATH="` + m.plist + `"`,
		`"$EUID" -ne 0`: `0 -ne 0`,
	} {
		if strings.Count(copied, from) != 1 {
			t.Fatalf("install.sh has no %s", from)
		}
		copied = strings.Replace(copied, from, to, 1)
	}
	for _, real := range []string{"/usr/local/bin/", "/Library/LaunchDaemons/"} {
		if strings.Contains(copied, real) {
			t.Fatalf("the copy would still change %s", real)
		}
	}
	m.write("install.sh", copied)
	for name, body := range map[string]string{
		"uname":     `case "$1" in -s) echo Darwin ;; -m) echo arm64 ;; esac`,
		"launchctl": `echo "launchctl $*" >> "$CALLS"`,
		"chown":     `:`,
		"sleep":     `:`,
		// curl -fsSL <address> -o <file>
		"curl": `echo "curl $(ls -ld "$(dirname "$4")" | cut -c1-10) $4" >> "$CALLS"
file="$SERVED/$(basename "$2")"; [ -f "$file" ] || exit 22; cp "$file" "$4"`,
	} {
		m.write("stubs/"+name, "#!/bin/sh\n"+body+"\n")
	}
	return m
}

func (m *machine) write(name, body string) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.dir, name), []byte(body), 0o755); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) run(args ...string) (output, calls string, ok bool) {
	m.t.Helper()
	log := filepath.Join(m.dir, "calls")
	cmd := exec.Command(m.shell, append([]string{filepath.Join(m.dir, "install.sh")}, args...)...)
	cmd.Env = []string{
		"PATH=" + filepath.Join(m.dir, "stubs") + ":/usr/bin:/bin", "SERVED=" + m.served, "CALLS=" + log,
	}
	out, err := cmd.CombinedOutput()
	written, _ := os.ReadFile(log)
	// Nobody else can put a file where a download goes, and nothing is left.
	for _, line := range strings.Split(string(written), "\n") {
		if call := strings.Fields(line); len(call) == 3 && call[0] == "curl" {
			if folder := filepath.Dir(call[2]); call[1] != "drwx------" {
				m.t.Errorf("downloaded to %s with %s, not to a private folder", folder, call[1])
			} else if _, err := os.Stat(folder); err == nil {
				m.t.Errorf("left %s behind", folder)
			}
		}
	}
	return string(out), string(written), err == nil
}

func (m *machine) installed() string {
	content, _ := os.ReadFile(m.agent)
	return string(content)
}

func checksumOf(content string) string {
	return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(content)), agentFile)
}

// Both ways to a new agent: the first installation and an update.
var ways = map[string][]string{
	"install": {"--token", "one-time"},
	"update":  {"--update"},
}

func TestVerifiedAgentIsInstalled(t *testing.T) {
	for way, args := range ways {
		t.Run(way, func(t *testing.T) {
			m := newMachine(t)
			m.write("bin/manzen-agent", "old agent")
			m.write("agent.plist", "old service")
			m.write("served/"+agentFile, newAgent)
			m.write("served/checksums.txt", strings.Replace(checksumOf("another"), "arm64", "amd64", 1)+checksumOf(newAgent))
			out, calls, ok := m.run(args...)
			if !ok || m.installed() != newAgent {
				t.Fatalf("not installed: %s", out)
			}
			if info, err := os.Stat(m.agent); err != nil || info.Mode().Perm() != 0o755 {
				t.Errorf("mode %v, %v", info.Mode(), err)
			}
			if strings.Count(calls, "curl drwx------ ") != 2 {
				t.Errorf("want two private downloads:\n%s", calls)
			}
			enrolled := strings.Contains(calls, "agent enroll --token one-time")
			restarted := strings.Contains(calls, "launchctl kickstart -k system/com.manzen.agent")
			started := strings.Contains(calls, "launchctl bootstrap system "+m.plist)
			if enrolled != (way == "install") || started != enrolled || restarted != (way == "update") {
				t.Errorf("enrolled %v, started %v, restarted %v:\n%s", enrolled, started, restarted, calls)
			}
		})
	}
}

func TestNothingChangesWithoutAVerifiedAgent(t *testing.T) {
	for name, served := range map[string]map[string]string{
		"no download":               {"checksums.txt": checksumOf(newAgent)},
		"no checksums":              {agentFile: newAgent},
		"another checksum":          {agentFile: newAgent, "checksums.txt": checksumOf("another")},
		"no checksum for this file": {agentFile: newAgent, "checksums.txt": strings.Replace(checksumOf(newAgent), "arm64", "amd64", 1)},
		"an empty checksum":         {agentFile: newAgent, "checksums.txt": "  " + agentFile + "\n"},
	} {
		for way, args := range ways {
			t.Run(name+" "+way, func(t *testing.T) {
				m := newMachine(t)
				m.write("bin/manzen-agent", "old agent")
				m.write("agent.plist", "old service")
				for file, content := range served {
					m.write("served/"+file, content)
				}
				out, calls, ok := m.run(args...)
				if name == "no checksums" && !strings.Contains(out, "Nothing was installed.") {
					t.Errorf("no reason given: %s", out)
				}
				if ok || m.installed() != "old agent" {
					t.Errorf("succeeded %v, installed %q: %s", ok, m.installed(), out)
				}
				if strings.Contains(calls, "launchctl") || strings.Contains(calls, "agent ") {
					t.Errorf("went on:\n%s", calls)
				}
			})
		}
	}
}

// A service that is not loaded can't be restarted, so the update starts it. If
// that fails too, the person learns that the new agent doesn't run (BUG-346).
func TestUpdateWithoutARunningService(t *testing.T) {
	for name, test := range map[string]struct {
		fails  string
		starts bool
	}{
		"it can be started":   {"kickstart", true},
		"it can't be started": {"kickstart|bootstrap", false},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.write("bin/manzen-agent", "old agent")
			m.write("agent.plist", "old service")
			m.write("served/"+agentFile, newAgent)
			m.write("served/checksums.txt", checksumOf(newAgent))
			m.write("stubs/launchctl", "#!/bin/sh\necho \"launchctl $*\" >> \"$CALLS\"\ncase \"$1\" in "+test.fails+") exit 113 ;; esac\n")
			out, calls, ok := m.run("--update")
			if m.installed() != newAgent {
				t.Fatalf("not installed: %s", out)
			}
			if !strings.Contains(calls, "launchctl bootstrap system "+m.plist) || strings.Contains(calls, "enroll") {
				t.Errorf("want a start without an enrollment:\n%s", calls)
			}
			if plist, _ := os.ReadFile(m.plist); string(plist) != "old service" {
				t.Errorf("the service file changed: %s", plist)
			}
			explained := strings.Contains(out, "it does not run") && strings.Contains(out, "/var/log/manzen-agent.log")
			if ok != test.starts || explained == test.starts || strings.Contains(calls, "agent version") != test.starts {
				t.Errorf("succeeded %v, explained %v:\n%s%s", ok, explained, out, calls)
			}
		})
	}
}

func TestUpdateNeedsAnInstalledAgent(t *testing.T) {
	m := newMachine(t)
	m.write("served/"+agentFile, newAgent)
	m.write("served/checksums.txt", checksumOf(newAgent))
	if out, calls, ok := m.run("--update"); ok || calls != "" || m.installed() != "" {
		t.Errorf("succeeded %v: %s%s", ok, out, calls)
	}
}

// The release publishes the file that install.sh asks for, in its format.
func TestReleasePublishesChecksums(t *testing.T) {
	workflow, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	const command = "sha256sum manzen-agent-* > checksums.txt"
	made := strings.Index(string(workflow), command)
	if made < 0 || made > strings.Index(string(workflow), "softprops/action-gh-release") {
		t.Fatal("no checksums before the release is created")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum is not on this Mac; CI runs this on Linux")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, agentFile), []byte(newAgent), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "checksums.txt")); string(got) != checksumOf(newAgent) {
		t.Errorf("got %q", got)
	}
}

// The commands that people paste: they stop when the installer can't be loaded,
// and use a private folder that is gone afterwards.
func TestReadmeCommands(t *testing.T) {
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	var commands []string
	for i, block := range strings.Split(string(readme), "```") {
		if i%2 == 1 && strings.Contains(block, "sudo bash") {
			commands = append(commands, strings.TrimPrefix(block, "bash\n"))
		}
	}
	if len(commands) != 2 {
		t.Fatalf("want the commands to install and to update, got %d", len(commands))
	}
	for _, command := range commands {
		for _, shell := range []string{"bash", "zsh"} {
			if _, err := exec.LookPath(shell); err != nil {
				continue
			}
			for _, served := range []bool{true, false} {
				m := newMachine(t)
				m.write("stubs/sudo", "#!/bin/sh\necho \"sudo $*\" >> \"$CALLS\"\n[ -s \"$2\" ]\n")
				if served {
					m.write("served/install.sh", "echo")
				}
				m.write("install.sh", strings.Replace(command, "<YOUR_ONE_TIME_TOKEN>", "one-time", 1))
				m.shell = shell
				out, calls, ok := m.run()
				if ok != served || strings.Contains(calls, "sudo") != served {
					t.Errorf("%s, installer loaded %v: succeeded %v\n%s%s", shell, served, ok, out, calls)
				}
				if strings.Count(calls, "curl drwx------ ") != 1 {
					t.Errorf("not in a private folder:\n%s", calls)
				}
			}
		}
	}
}
