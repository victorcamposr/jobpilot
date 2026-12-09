package resume

import (
	"slices"
	"strings"
	"testing"
)

func TestContactLabels(t *testing.T) {
	d := &Doc{Lang: PT, Name: "Ana Example", Location: "Cidade, UF", Email: "ana@example.com", Phone: "+00 00 0000-0000",
		LinkedIn: "linkedin.com/in/ana-example", GitHub: "github.com/ana-example"}
	want := []string{"Cidade, UF", "Telefone: +00 00 0000-0000", "E-mail: ana@example.com",
		"LinkedIn: linkedin.com/in/ana-example", "GitHub: github.com/ana-example"}
	if got := d.Contact(); !slices.Equal(got, want) {
		t.Errorf("pt contact %q, want %q", got, want)
	}
	d.Lang, d.Phone = EN, ""
	want = []string{"Cidade, UF", "Email: ana@example.com", "LinkedIn: linkedin.com/in/ana-example", "GitHub: github.com/ana-example"}
	if got := d.Contact(); !slices.Equal(got, want) {
		t.Errorf("en contact %q, want %q", got, want)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "Email: ana@example.com | LinkedIn:") {
		t.Error("the HTML contact line has no labels")
	}
}
