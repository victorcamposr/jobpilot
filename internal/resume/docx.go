package resume

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"strings"
	"time"
)

// RenderDOCX writes the resume as a Word document built by hand: one column,
// real heading styles, a bullet list, no tables, no text boxes. Some ATSs
// (Gupy among them) parse DOCX better than PDF.
func RenderDOCX(d *Doc) ([]byte, error) {
	var body strings.Builder
	w := &docxWriter{b: &body}
	l := d.labels()

	w.para("Title", run{text: d.Name})
	if d.Headline != "" {
		w.para("Subtitle", run{text: d.Headline})
	}
	w.para("", run{text: strings.Join(d.Contact(), " | ")})

	if len(d.Summary) > 0 {
		w.para("Heading1", run{text: l.Summary})
		var parts []string
		for _, b := range d.Summary {
			parts = append(parts, sentence(b.Text))
		}
		w.para("", run{text: strings.Join(parts, " ")})
	}
	if len(d.Skills) > 0 || len(d.Studying) > 0 {
		w.para("Heading1", run{text: l.Skills})
		for _, g := range d.Skills {
			w.para("", run{text: g.Label + ": ", bold: true}, run{text: strings.Join(g.Skills, ", ")})
		}
		if len(d.Studying) > 0 {
			w.para("", run{text: l.Studying + ": ", bold: true}, run{text: strings.Join(d.Studying, ", ")})
		}
	}
	entries := func(heading string, es []Entry) {
		if len(es) == 0 {
			return
		}
		w.para("Heading1", run{text: heading})
		for _, e := range es {
			head := []run{{text: e.Title, bold: true}}
			if e.Org != "" {
				head = append(head, run{text: " | " + e.Org})
			}
			if e.URL != "" {
				head = append(head, run{text: " | " + e.URL})
			}
			head = append(head, run{text: " | " + d.DateRange(e.Start, e.End)})
			w.para("EntryHead", head...)
			if e.Line != "" {
				w.para("", run{text: sentence(e.Line)})
			}
			for _, b := range e.Bullets {
				w.para("ListBullet", run{text: b.Text})
			}
		}
	}
	entries(l.Experience, d.Experience)
	entries(l.Projects, d.Projects)
	if len(d.Education) > 0 {
		w.para("Heading1", run{text: l.Education})
		for _, e := range d.Education {
			rs := []run{{text: e.Course, bold: true}, {text: " | " + e.Institution + " | " + d.DateRange(e.Start, e.End)}}
			if e.Status != "" {
				rs = append(rs, run{text: " (" + e.Status + ")"})
			}
			w.para("", rs...)
		}
	}
	if len(d.Languages) > 0 {
		w.para("Heading1", run{text: l.Languages})
		w.para("", run{text: strings.Join(d.Languages, ", ")})
	}

	document := xml.Header + `<w:document xmlns:w="` + nsW + `"><w:body>` + body.String() +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="567" w:right="680" w:bottom="510" w:left="680" w:header="0" w:footer="0" w:gutter="0"/></w:sectPr>` +
		`</w:body></w:document>`

	core := xml.Header + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
		`<dc:title>` + esc(d.Title) + `</dc:title><dc:creator>` + esc(d.Name) + `</dc:creator></cp:coreProperties>`

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := []struct{ name, body string }{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rootRels},
		{"docProps/core.xml", core},
		{"word/_rels/document.xml.rels", documentRels},
		{"word/document.xml", document},
		{"word/styles.xml", stylesFor(d.Lang)},
		{"word/numbering.xml", numbering},
	}
	// A fixed timestamp keeps the output byte-for-byte stable.
	stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, f := range files {
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: stamp})
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write([]byte(f.body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

const nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

type run struct {
	text string
	bold bool
}

type docxWriter struct{ b *strings.Builder }

func (w *docxWriter) para(style string, runs ...run) {
	w.b.WriteString("<w:p>")
	if style != "" {
		w.b.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
	}
	for _, r := range runs {
		w.b.WriteString("<w:r>")
		if r.bold {
			w.b.WriteString("<w:rPr><w:b/></w:rPr>")
		}
		w.b.WriteString(`<w:t xml:space="preserve">` + esc(r.text) + "</w:t></w:r>")
	}
	w.b.WriteString("</w:p>")
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

const contentTypes = xml.Header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
	`<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>` +
	`<Override PartName="/word/numbering.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"/>` +
	`<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>` +
	`</Types>`

const rootRels = xml.Header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>` +
	`</Relationships>`

const documentRels = xml.Header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering" Target="numbering.xml"/>` +
	`</Relationships>`

// Styles follow the HTML: Arial, dark blue name and headings, a blue rule
// under each heading. Sizes are in half points.
const styles = xml.Header + `<w:styles xmlns:w="` + nsW + `">` +
	`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Arial" w:hAnsi="Arial" w:eastAsia="Arial" w:cs="Arial"/><w:color w:val="1F2933"/><w:sz w:val="19"/><w:szCs w:val="19"/><w:lang w:val="en-US"/></w:rPr></w:rPrDefault>` +
	`<w:pPrDefault><w:pPr><w:spacing w:after="40" w:line="252" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:spacing w:after="0"/></w:pPr><w:rPr><w:b/><w:color w:val="0F2A3D"/><w:sz w:val="40"/><w:szCs w:val="40"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Subtitle"><w:name w:val="Subtitle"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:spacing w:before="40" w:after="60"/></w:pPr><w:rPr><w:b/><w:color w:val="1D5F8A"/><w:sz w:val="23"/><w:szCs w:val="23"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:pBdr><w:bottom w:val="single" w:sz="8" w:space="1" w:color="1D5F8A"/></w:pBdr><w:spacing w:before="140" w:after="60"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:caps/><w:color w:val="0F2A3D"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="EntryHead"><w:name w:val="Entry Heading"/><w:basedOn w:val="Normal"/><w:next w:val="ListBullet"/><w:pPr><w:keepNext/><w:spacing w:before="80" w:after="20"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="ListBullet"><w:name w:val="List Bullet"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr><w:spacing w:after="20"/><w:ind w:left="320" w:hanging="200"/></w:pPr></w:style>` +
	`</w:styles>`

func stylesFor(l Lang) string {
	if l == PT {
		return strings.Replace(styles, `w:val="en-US"`, `w:val="pt-BR"`, 1)
	}
	return styles
}

const numbering = xml.Header + `<w:numbering xmlns:w="` + nsW + `">` +
	`<w:abstractNum w:abstractNumId="0"><w:multiLevelType w:val="singleLevel"/><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="bullet"/><w:lvlText w:val="•"/><w:lvlJc w:val="left"/><w:pPr><w:ind w:left="320" w:hanging="200"/></w:pPr><w:rPr><w:rFonts w:ascii="Arial" w:hAnsi="Arial"/></w:rPr></w:lvl></w:abstractNum>` +
	`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>` +
	`</w:numbering>`
