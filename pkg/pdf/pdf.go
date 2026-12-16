// Package pdf downloads PDFs and extracts text from them.
//
// Text quality: poppler-utils' pdftotext gives by far the cleanest text and is
// used when installed; the pure-Go fallback (ledongthuc/pdf) is rougher.
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/hossam1522/VerifiSci/pkg/client"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/ledongthuc/pdf"
)

var (
	exitKeywords = []string{
		"references", "bibliography", "acknowledgments", "acknowledgements",
		"appendix", "appendices", "author contributions", "competing interests",
		"funding", "data availability", "code availability", "declarations",
	}

	exitPattern = regexp.MustCompile(
		`^(?i)(?:(?:section\s+)?(?:\d+|[ivxlcdm]+)(?:\.\d+)*[\.:\)]?\s+)?(` +
			strings.Join(exitKeywords, "|") +
			`)(?:\s*[:\-–—\.]|\s*$)`,
	)

	inlineAckPattern = regexp.MustCompile(`(?i)\b(?:acknowledg(?:e)?ments?|ackno\s*wledg(?:e)?ments?|references|refer\s*ences|bibliography)\b`)
	nextSecPattern   = regexp.MustCompile(`^\d+\s+[A-Z][a-zA-Z\s]{2,40}$`)

	ligatures = strings.NewReplacer("ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl", "ﬅ", "st", "ﬆ", "st")
)

var (
	maxPDFBytes         int64 = 30 << 20
	pdftotextTimeout          = 60 * time.Second
	allowPrivateForTest bool  // tests only: disables the SSRF dial guard
)

// blockedIP reports addresses the downloader must never connect to.
func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast()
}

// ssrfControl runs at dial time on the resolved address, so it also covers
// redirects and DNS rebinding.
func ssrfControl(network, address string, _ syscall.RawConn) error {
	if allowPrivateForTest {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || blockedIP(ip) {
		return fmt.Errorf("blocked address %q", host)
	}
	return nil
}

func newClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: ssrfControl}
	return &http.Client{
		Timeout: 35 * time.Second,
		Transport: &http.Transport{
			Proxy:       nil, // a proxy would bypass the dial guard
			DialContext: d.DialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return checkScheme(req.URL.Scheme)
		},
	}
}

func checkScheme(s string) error {
	if s != "http" && s != "https" {
		return fmt.Errorf("unsupported URL scheme %q", s)
	}
	return nil
}

// truncateRunes cuts s to at most n runes (n < 0: unlimited).
func truncateRunes(s string, n int) string {
	if n < 0 {
		return s
	}
	if len(s) <= n { // bytes >= runes
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func clean(s string, maxChars int) string {
	return truncateRunes(ligatures.Replace(strings.ToValidUTF8(s, "")), maxChars)
}

// DownloadAndExtractPDFText downloads a PDF (http/https only, max 30MB, private
// addresses blocked) and returns its text. maxChars: -1 unlimited, 0..n
// truncates to n runes, < -1 is an error.
func DownloadAndExtractPDFText(url string, maxChars int) (string, error) {
	if maxChars < -1 {
		return "", fmt.Errorf("invalid maxChars %d", maxChars)
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}
	if err := checkScheme(req.URL.Scheme); err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", client.DefaultUserAgent)

	resp, err := newClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("PDF download returned status %d", resp.StatusCode)
	}

	pdfData, err := io.ReadAll(io.LimitReader(resp.Body, maxPDFBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(pdfData)) > maxPDFBytes {
		return "", fmt.Errorf("PDF exceeds %d bytes limit", maxPDFBytes)
	}
	return extractText(pdfData, maxChars)
}

func extractText(pdfData []byte, maxChars int) (string, error) {
	// Method 1: pdftotext CLI (poppler-utils), the most accurate.
	if p, err := exec.LookPath("pdftotext"); err == nil {
		if tmp, err := os.CreateTemp("", "verifisci-*.pdf"); err == nil {
			defer os.Remove(tmp.Name())
			_, werr := tmp.Write(pdfData)
			_ = tmp.Close()
			if werr == nil {
				ctx, cancel := context.WithTimeout(context.Background(), pdftotextTimeout)
				defer cancel()
				cmd := exec.CommandContext(ctx, p, "-l", "50", tmp.Name(), "-")
				var out bytes.Buffer
				cmd.Stdout = &out
				if cmd.Run() == nil && out.Len() > 0 {
					return clean(out.String(), maxChars), nil
				}
			}
		}
	}

	// Method 2: pure Go.
	text, err := goExtract(pdfData, maxChars)
	if err != nil {
		return "", err
	}
	return clean(text, maxChars), nil
}

// goExtract parses with ledongthuc/pdf, converting parser panics to errors.
func goExtract(pdfData []byte, maxChars int) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text, err = "", fmt.Errorf("PDF parse panic: %v", r)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(pdfData), int64(len(pdfData)))
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	numPages := reader.NumPage()
	if numPages > 50 {
		numPages = 50
	}
	for pageNum := 1; pageNum <= numPages; pageNum++ {
		p := reader.Page(pageNum)
		if p.V.IsNull() {
			continue
		}
		rows, rerr := p.GetTextByRow()
		if rerr == nil && len(rows) > 0 {
			for _, row := range rows {
				var line strings.Builder
				for _, word := range row.Content {
					line.WriteString(word.S)
					line.WriteString(" ")
				}
				sb.WriteString(strings.TrimSpace(line.String()))
				sb.WriteString("\n")
			}
		} else if t, perr := p.GetPlainText(nil); perr == nil {
			sb.WriteString(t)
		}
		sb.WriteString("\n\n")
		if maxChars >= 0 && sb.Len() > maxChars*4 { // ligature replace only shrinks/grows slightly; slack for UTF-8
			break
		}
	}
	return sb.String(), nil
}

func ExtractSection(text string, sectionNames []string, maxChars int) string {
	if text == "" {
		return ""
	}
	if maxChars <= 0 {
		maxChars = 5000
	}

	escapedNames := make([]string, len(sectionNames))
	for i, s := range sectionNames {
		escapedNames[i] = regexp.QuoteMeta(s)
	}

	headerPattern := regexp.MustCompile(
		`^(?i)(?:(?:section\s+)?(?:\d+|[ivxlcdm]+)(?:\.\d+)*[\.:\)]?\s+)?(` +
			strings.Join(escapedNames, "|") +
			`)(?:\s*[:\-–—\.]|\s+and\s+.*|\s+remarks|\s*$)`,
	)
	// Inline header: many PDF extractors glue the previous sentence and the
	// section heading into one long line (e.g. "...training set. 7 Conclusion").
	// The anchored pattern above never fires there, so also accept a heading
	// at a word boundary when it ENDS the line (optionally after punctuation).
	// Numbered inline heading with body text following on the same line,
	// e.g. "...sentences. 7 Conclusion In this work, we presented ...".
	// Requires the section number so mid-sentence mentions never match.
	numberedInlinePattern := regexp.MustCompile(
		`(?i)(?:^|\s)(?:\d+|[ivxlcdm]+)(?:\.\d+)*[\.:\\)]?\s+(?:` +
			strings.Join(escapedNames, "|") +
			`)(?:\s*[:\-–—\.]|\s+and\s+.*|\s+remarks)?\s+`,
	)
	inlineHeaderPattern := regexp.MustCompile(
		`(?i)(?:^|\s)(?:(?:section\s+)?(?:\d+|[ivxlcdm]+)(?:\.\d+)*[\.:\)]?\s+)?(?:` +
			strings.Join(escapedNames, "|") +
			`)(?:\s*[:\-–—\.]|\s+and\s+.*|\s+remarks)?\s*$`,
	)

	lines := strings.Split(text, "\n")
	inSection := false
	var collectedLines []string
	chars := 0

	for _, line := range lines {
		stripped := strings.TrimSpace(line)
		if stripped == "" {
			if inSection && len(collectedLines) > 0 && collectedLines[len(collectedLines)-1] != "" {
				collectedLines = append(collectedLines, "")
			}
			continue
		}

		if !inSection {
			if len(stripped) < 80 && headerPattern.MatchString(stripped) {
				inSection = true
				continue
			}
			if inlineHeaderPattern.MatchString(stripped) {
				inSection = true
				continue
			}
			// Fallback: heading glued mid-line with body text following it on
			// the SAME line (common in two-column PDFs). Only accept a
			// numbered heading ("7 Conclusion ...body...") so plain
			// mid-sentence mentions ("In conclusion, ...") never trigger.
			if loc := numberedInlinePattern.FindStringSubmatchIndex(stripped); loc != nil {
				inSection = true
				rest := strings.TrimSpace(stripped[loc[1]:])
				if rest != "" {
					collectedLines = append(collectedLines, rest)
					chars += len(rest)
					if chars > maxChars {
						collectedLines = append(collectedLines, "[...truncated...]")
						break
					}
				}
				continue
			}
		}

		if inSection {
			if len(stripped) < 80 && (exitPattern.MatchString(stripped) || nextSecPattern.MatchString(stripped)) {
				break
			}

			if loc := inlineAckPattern.FindStringIndex(stripped); loc != nil {
				prefix := strings.TrimSpace(stripped[:loc[0]])
				if prefix != "" {
					collectedLines = append(collectedLines, prefix)
				}
				break
			}

			collectedLines = append(collectedLines, stripped)
			chars += len(stripped)
			if chars > maxChars {
				collectedLines = append(collectedLines, "[...truncated...]")
				break
			}
		}
	}

	if len(collectedLines) == 0 {
		return ""
	}

	var paragraphs []string
	var currentP []string
	for _, l := range collectedLines {
		if l == "" {
			if len(currentP) > 0 {
				paragraphs = append(paragraphs, strings.Join(currentP, " "))
				currentP = nil
			}
		} else if l == "[...truncated...]" {
			if len(currentP) > 0 {
				paragraphs = append(paragraphs, strings.Join(currentP, " "))
				currentP = nil
			}
			paragraphs = append(paragraphs, l)
		} else {
			currentP = append(currentP, l)
		}
	}
	if len(currentP) > 0 {
		paragraphs = append(paragraphs, strings.Join(currentP, " "))
	}

	return strings.Join(paragraphs, "\n\n")
}
