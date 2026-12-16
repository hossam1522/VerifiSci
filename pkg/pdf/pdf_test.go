package pdf

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractSection(t *testing.T) {
	sampleDoc := `
1 Introduction
Here is some intro text.

6 Conclusion
In this work, we presented the Transformer architecture.
It replaces recurrence with self-attention.

References
[1] Vaswani et al.
`

	section := ExtractSection(sampleDoc, []string{"conclusion", "conclusions"}, 1000)
	if !strings.Contains(section, "we presented the Transformer architecture") {
		t.Errorf("ExtractSection() failed to extract conclusion. Got:\n%s", section)
	}
	if strings.Contains(section, "References") || strings.Contains(section, "Vaswani et al.") {
		t.Errorf("ExtractSection() failed to cut off before References. Got:\n%s", section)
	}
}

func TestExtractSectionInlineHeading(t *testing.T) {
	// Real-world shape from ledongthuc/pdf row extraction: the previous
	// section's last sentence and the numbered heading share one long line.
	sampleDoc := "We evaluate on the WSJ training set of 40K sentences. 7 Conclusion\n" +
		"In this work, we presented the Transformer architecture.\n" +
		"It replaces recurrence with self-attention.\n\n" +
		"References\n[1] Vaswani et al.\n"
	section := ExtractSection(sampleDoc, []string{"conclusion", "conclusions"}, 1000)
	if !strings.Contains(section, "we presented the Transformer architecture") {
		t.Errorf("ExtractSection() failed inline-heading extraction. Got:\n%s", section)
	}
	if strings.Contains(section, "References") || strings.Contains(section, "Vaswani et al.") {
		t.Errorf("ExtractSection() failed to cut off before References. Got:\n%s", section)
	}
	// A mid-sentence mention must not start the section.
	mentionDoc := "In conclusion, the baseline remains strong on all tasks.\n" +
		"More experiments follow in the appendix.\n"
	got := ExtractSection(mentionDoc, []string{"conclusion", "conclusions"}, 1000)
	if strings.Contains(got, "baseline remains strong") {
		t.Errorf("ExtractSection() must not trigger on mid-sentence mention. Got:\n%s", got)
	}
}

func TestExtractSectionGarbledExit(t *testing.T) {
	// ledongthuc/pdf often splits words with stray spaces:
	// "Ackno wledgements", "Refer ences". The section must still stop there.
	sampleDoc := "7 Conclusion\n" +
		"In this work, we presented the Transformer architecture.\n" +
		"The code is available online. Ackno wledgements We thank our colleagues. Refer ences [1] Vaswani et al.\n"
	section := ExtractSection(sampleDoc, []string{"conclusion", "conclusions"}, 1000)
	if !strings.Contains(section, "we presented the Transformer architecture") {
		t.Errorf("ExtractSection() lost conclusion. Got:\n%s", section)
	}
	if strings.Contains(section, "Vaswani et al.") || strings.Contains(section, "We thank our colleagues") {
		t.Errorf("ExtractSection() did not cut at garbled acknowledgements. Got:\n%s", section)
	}
}

func TestTruncateAndLigatures(t *testing.T) {
	if got := clean("ﬁnal ﬂow ﬃ", -1); got != "final flow ffi" {
		t.Errorf("got %q", got)
	}
	if got := truncateRunes("héllo", 2); got != "hé" {
		t.Errorf("got %q", got)
	}
	if got := truncateRunes("日本語", 0); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestDownloadGuards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 2000))
	}))
	defer srv.Close()

	if _, err := DownloadAndExtractPDFText(srv.URL, 10); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("loopback should be blocked, got %v", err)
	}
	if _, err := DownloadAndExtractPDFText("file:///etc/passwd", 10); err == nil {
		t.Error("file scheme should fail")
	}
	if _, err := DownloadAndExtractPDFText(srv.URL, -2); err == nil {
		t.Error("maxChars < -1 should fail")
	}

	allowPrivateForTest = true
	oldMax := maxPDFBytes
	defer func() { allowPrivateForTest = false; maxPDFBytes = oldMax }()
	maxPDFBytes = 1000
	if _, err := DownloadAndExtractPDFText(srv.URL, 10); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("size cap expected, got %v", err)
	}
	maxPDFBytes = oldMax
	if _, err := DownloadAndExtractPDFText(srv.URL, 10); err == nil { // not a PDF: parse error, not a panic
		t.Error("garbage should error")
	}
}
