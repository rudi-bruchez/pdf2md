package clean

import "testing"

func TestRenderMergesPagesWithBlankLine(t *testing.T) {
	got := Render([]string{"# Titre\nun", "deux\n"}, false)
	want := "# Titre\nun\n\ndeux\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRenderNormalizesCRLFAndTrailingSpaces(t *testing.T) {
	got := Render([]string{"a  \r\nb\t\r\n"}, false)
	want := "a\nb\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRenderCollapsesExtraBlankLines(t *testing.T) {
	got := Render([]string{"a\n\n\n\n\nb"}, false)
	want := "a\n\nb\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRenderDehyphenates(t *testing.T) {
	got := Render([]string{"con-\nscience humaine"}, false)
	want := "conscience humaine\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRenderRawKeepsHyphen(t *testing.T) {
	got := Render([]string{"con-\nscience"}, true)
	want := "con-\nscience\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRenderPreservesTableRow(t *testing.T) {
	in := "| a | b |\n| - | - |\n| 1 | 2 |"
	got := Render([]string{in}, false)
	want := in + "\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
