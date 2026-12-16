package pdf

import (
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
