package mapany

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Baseline maps "<import-path> <owner>" to the allowed occurrence count.
type Baseline map[string]int

// LoadBaseline parses a baseline file with lines of the form
// "<import-path> <owner> <count>". Blank lines and lines starting with '#'
// are ignored. A missing file or malformed line returns an error so the gate
// fails closed and a deleted baseline cannot disable it.
func LoadBaseline(path string) (Baseline, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("mapany: open baseline %s: %w", path, err)
	}
	defer f.Close()

	b := make(Baseline)
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, fmt.Errorf("mapany: baseline %s:%d: want \"<import-path> <owner> <count>\", got %q", path, lineNo, line)
		}
		count, err := strconv.Atoi(fields[2])
		if err != nil || count < 0 {
			return nil, fmt.Errorf("mapany: baseline %s:%d: invalid count %q", path, lineNo, fields[2])
		}
		b[fields[0]+" "+fields[1]] = count
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("mapany: read baseline %s: %w", path, err)
	}
	return b, nil
}
