package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strings"
)

type epubExtractor struct{}

func (epubExtractor) Supports(mime string) bool {
	return mime == "application/epub+zip"
}

func (epubExtractor) Extract(data []byte, _ string) (Result, error) {
	text, err := extractEPUB(data)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: text, Language: "epub"}, nil
}

func extractEPUB(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("epub zip: %w", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			continue
		}
		files[path.Clean("/"+f.Name)] = b
	}

	opfPath, err := epubOPFPath(files)
	if err != nil {
		return "", err
	}
	opfDir := path.Dir(opfPath)
	opf := files[opfPath]
	if len(opf) == 0 {
		return "", fmt.Errorf("epub: missing opf %s", opfPath)
	}

	hrefs, err := epubSpineHrefs(opf)
	if err != nil {
		return "", err
	}
	if len(hrefs) == 0 {
		hrefs = epubFallbackHTML(files)
	}

	var parts []string
	for _, href := range hrefs {
		full := path.Clean("/" + path.Join(opfDir, href))
		raw, ok := files[full]
		if !ok {
			// try without leading slash normalization variants
			for k, v := range files {
				if strings.HasSuffix(k, "/"+href) || k == "/"+href {
					raw = v
					ok = true
					full = k
					break
				}
			}
		}
		if !ok {
			continue
		}
		text := StripHTML(raw)
		if text == "" {
			continue
		}
		title := path.Base(full)
		parts = append(parts, "--- "+title+" ---\n\n"+text)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("epub: no extractable text")
	}
	return strings.Join(parts, "\n\n"), nil
}

func epubOPFPath(files map[string][]byte) (string, error) {
	container := files["/META-INF/container.xml"]
	if len(container) == 0 {
		for k, v := range files {
			if strings.HasSuffix(strings.ToLower(k), "/meta-inf/container.xml") {
				container = v
				break
			}
		}
	}
	if len(container) == 0 {
		return "", fmt.Errorf("epub: missing META-INF/container.xml")
	}
	var root struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := xml.Unmarshal(container, &root); err != nil {
		return "", fmt.Errorf("epub container.xml: %w", err)
	}
	if len(root.Rootfiles) == 0 || root.Rootfiles[0].FullPath == "" {
		return "", fmt.Errorf("epub: no rootfile in container.xml")
	}
	return path.Clean("/" + root.Rootfiles[0].FullPath), nil
}

func epubSpineHrefs(opf []byte) ([]string, error) {
	type item struct {
		ID   string `xml:"id,attr"`
		Href string `xml:"href,attr"`
	}
	type spineItem struct {
		IDRef string `xml:"idref,attr"`
	}
	var doc struct {
		Manifest []item      `xml:"manifest>item"`
		Spine    []spineItem `xml:"spine>itemref"`
	}
	if err := xml.Unmarshal(opf, &doc); err != nil {
		return nil, fmt.Errorf("epub opf: %w", err)
	}
	byID := make(map[string]string, len(doc.Manifest))
	for _, it := range doc.Manifest {
		if it.ID != "" && it.Href != "" {
			byID[it.ID] = it.Href
		}
	}
	var hrefs []string
	for _, s := range doc.Spine {
		if h, ok := byID[s.IDRef]; ok {
			hrefs = append(hrefs, h)
		}
	}
	return hrefs, nil
}

func epubFallbackHTML(files map[string][]byte) []string {
	var hrefs []string
	for name := range files {
		low := strings.ToLower(name)
		if strings.HasSuffix(low, ".xhtml") || strings.HasSuffix(low, ".html") {
			if strings.Contains(low, "meta-inf") {
				continue
			}
			hrefs = append(hrefs, strings.TrimPrefix(name, "/"))
		}
	}
	return hrefs
}
