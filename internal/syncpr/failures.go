package syncpr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
)

// Failures is a sync's failure issue in Repo. Leo finds it by Marker, whose argument is the key
// of the failure, such as the commit it happened at.
type Failures struct {
	Repo   string
	Title  string
	Marker string
}

// Report opens or updates the failure issue for a failure at key: summary, a link to the run at
// runURL, and the end of the job's log. If someone closed the last one, only a failure at another
// key opens a new one.
func (f Failures) Report(ctx context.Context, c *gh.Client, key, summary, runURL, log string) error {
	issues, err := c.LeoIssues(ctx, f.Repo, f.Marker)
	if err != nil {
		return err
	}
	body := failureBody(summary, runURL, log) + "\n\n" + gh.Marker(f.Marker, key)
	for _, is := range issues {
		if !is.Open {
			continue
		}
		if is.Title == f.Title && is.Body == body {
			return nil
		}
		return c.EditIssue(ctx, f.Repo, is.Number, f.Title, body)
	}
	if len(issues) > 0 {
		last := issues[0]
		byPerson, err := c.ClosedByPerson(ctx, f.Repo, last.Number)
		if err != nil {
			return err
		}
		if args, _ := gh.ParseMarker(last.Body, f.Marker); byPerson && len(args) > 0 && args[0] == key {
			c.Logf("%s: someone closed #%d, the failure at %s, so I've left it closed", f.Repo, last.Number, gh.Short(key))
			return nil
		}
	}
	_, err = c.CreateIssue(ctx, f.Repo, f.Title, body)
	return err
}

// Close closes the open failure issues with comment.
func (f Failures) Close(ctx context.Context, c *gh.Client, comment string) error {
	issues, err := c.LeoIssues(ctx, f.Repo, f.Marker)
	if err != nil {
		return err
	}
	for _, is := range issues {
		if is.Open {
			if err := c.CloseIssue(ctx, f.Repo, is.Number, comment); err != nil {
				return err
			}
		}
	}
	return nil
}

func failureBody(summary, runURL, log string) string {
	var b strings.Builder
	b.WriteString(summary)
	if runURL != "" {
		fmt.Fprintf(&b, " [The run](%s) has the whole log.", runURL)
	}
	b.WriteString("\n\n")
	b.WriteString(logDetails(log))
	b.WriteString("I'll close this after the next sync succeeds.")
	return b.String()
}

const logLines, logBytes = 150, 50000

// LogTail returns the end of the log a job left at path, short enough for an issue, or why
// there's none to show.
func LogTail(path, job string) string {
	log, err := os.ReadFile(path)
	switch {
	case err != nil:
		return fmt.Sprintf("The %s job left no log: %v", job, err)
	case len(bytes.TrimSpace(log)) == 0:
		return fmt.Sprintf("The %s job left an empty log.", job)
	}
	return tail(string(log), logLines, logBytes)
}

// logDetails folds the end of a job's log into a collapsed block for an issue, followed by a
// blank line. It's empty when there's no log.
func logDetails(log string) string {
	if log == "" {
		return ""
	}
	// Leo trusts any marker in what it wrote, so a zero-width space breaks each comment opener.
	log = strings.ReplaceAll(log, "<!--", "<\u200b!--")
	fence := codeFence(log)
	return fmt.Sprintf("<details>\n<summary>End of the log</summary>\n\n%stext\n%s\n%s\n\n</details>\n\n", fence, strings.TrimRight(log, "\n"), fence)
}

// codeFence is longer than any run of backticks in text, so text can't close it.
func codeFence(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

// tail keeps the last lines of a log, and at most maxBytes of them, to stay inside GitHub's
// limit on an issue's length.
func tail(log string, lines, maxBytes int) string {
	log = strings.TrimRight(log, "\n")
	all := strings.Split(log, "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	tail := strings.Join(all, "\n")
	if len(tail) > maxBytes {
		tail = tail[len(tail)-maxBytes:]
		if i := strings.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		}
	}
	return tail
}
