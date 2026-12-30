package hosts

import (
	"fmt"
	"os"
	"strings"
)

var hostsFile = "/etc/hosts"

// SetHostsFile sets the hosts file path (for testing)
func SetHostsFile(path string) {
	hostsFile = path
}

// AddAlias adds an entry to /etc/hosts for internal service discovery.
func AddAlias(alias string) error {
	content, err := os.ReadFile(hostsFile)
	if err != nil {
		return err
	}

	lines := strings.Split(string(content), "\n")
	for _, line := range lines {
		if hasLocalAlias(line, alias) {
			return nil // Already exists
		}
	}

	f, err := os.OpenFile(hostsFile, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = fmt.Fprintf(f, "\n127.0.0.1  %s\n", alias)
	return err
}

// RemoveAlias removes an entry from /etc/hosts.
func RemoveAlias(alias string) error {
	content, err := os.ReadFile(hostsFile)
	if err != nil {
		return err
	}

	lines := strings.Split(string(content), "\n")
	var filtered []string
	for _, line := range lines {
		fields, comment, matched := removeLocalAlias(line, alias)
		if !matched {
			filtered = append(filtered, line)
			continue
		}
		if len(fields) <= 1 {
			continue
		}
		updated := strings.Join(fields, " ")
		if comment != "" {
			updated += " " + comment
		}
		filtered = append(filtered, updated)
	}

	return os.WriteFile(hostsFile, []byte(strings.Join(filtered, "\n")), 0644)
}

func hasLocalAlias(line, alias string) bool {
	fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
	if len(fields) < 2 || fields[0] != "127.0.0.1" {
		return false
	}
	for _, hostname := range fields[1:] {
		if hostname == alias {
			return true
		}
	}
	return false
}

func removeLocalAlias(line, alias string) ([]string, string, bool) {
	comment := ""
	content := line
	if commentIndex := strings.IndexByte(line, '#'); commentIndex >= 0 {
		content = line[:commentIndex]
		comment = line[commentIndex:]
	}
	fields := strings.Fields(content)
	if len(fields) < 2 || fields[0] != "127.0.0.1" {
		return nil, "", false
	}
	filtered := []string{fields[0]}
	matched := false
	for _, hostname := range fields[1:] {
		if hostname == alias {
			matched = true
			continue
		}
		filtered = append(filtered, hostname)
	}
	return filtered, comment, matched
}
