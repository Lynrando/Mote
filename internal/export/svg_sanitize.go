package export

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strings"
)

const svgNamespace = "http://www.w3.org/2000/svg"
const xlinkNamespace = "http://www.w3.org/1999/xlink"

var allowedSVGElements = map[string]string{
	"svg":                 "svg",
	"g":                   "g",
	"defs":                "defs",
	"symbol":              "symbol",
	"use":                 "use",
	"title":               "title",
	"desc":                "desc",
	"path":                "path",
	"rect":                "rect",
	"circle":              "circle",
	"ellipse":             "ellipse",
	"line":                "line",
	"polyline":            "polyline",
	"polygon":             "polygon",
	"text":                "text",
	"tspan":               "tspan",
	"textpath":            "textPath",
	"lineargradient":      "linearGradient",
	"radialgradient":      "radialGradient",
	"stop":                "stop",
	"pattern":             "pattern",
	"clippath":            "clipPath",
	"mask":                "mask",
	"marker":              "marker",
	"filter":              "filter",
	"fegaussianblur":      "feGaussianBlur",
	"fedropshadow":        "feDropShadow",
	"feoffset":            "feOffset",
	"feblend":             "feBlend",
	"fecolormatrix":       "feColorMatrix",
	"fecomposite":         "feComposite",
	"feflood":             "feFlood",
	"femerge":             "feMerge",
	"femergenode":         "feMergeNode",
	"femorphology":        "feMorphology",
	"fecomponenttransfer": "feComponentTransfer",
	"fefuncr":             "feFuncR",
	"fefuncg":             "feFuncG",
	"fefuncb":             "feFuncB",
	"fefunca":             "feFuncA",
	"style":               "style",
	"switch":              "switch",
}

var (
	svgCSSURLRe            = regexp.MustCompile(`(?i)url\(\s*([^)]*?)\s*\)`)
	svgCSSImportRe         = regexp.MustCompile(`(?is)@import\b[^;]*;?`)
	svgCSSDangerTokenRe    = regexp.MustCompile(`(?i)(expression\s*\(|javascript\s*:|vbscript\s*:|-moz-binding\s*:|behavior\s*:)`)
	svgXMLDeclRe           = regexp.MustCompile(`(?is)^\s*(?:<\?xml\b.*?\?>|<!doctype\b[^>]*>|<!--.*?-->)\s*`)
	svgURLCheckAttrNames   = map[string]bool{
		"fill": true, "stroke": true, "filter": true,
		"clip-path": true, "mask": true, "marker": true,
		"marker-start": true, "marker-mid": true, "marker-end": true,
	}
)

func sanitizeSVGCSSURLs(css string) string {
	return svgCSSURLRe.ReplaceAllStringFunc(css, func(full string) string {
		m := svgCSSURLRe.FindStringSubmatch(full)
		if len(m) != 2 {
			return "none"
		}
		target := strings.Trim(strings.TrimSpace(m[1]), `"'`)
		if strings.HasPrefix(target, "#") {
			return full
		}
		return "none"
	})
}

func sanitizeSVGCSS(css string) string {
	out := svgCSSImportRe.ReplaceAllString(css, "")
	out = svgCSSDangerTokenRe.ReplaceAllString(out, "")
	out = sanitizeSVGCSSURLs(out)
	return out
}

func hasUnsafeSVGURLRef(val string) bool {
	matches := svgCSSURLRe.FindAllStringSubmatch(val, -1)
	for _, m := range matches {
		if len(m) != 2 {
			return true
		}
		target := strings.Trim(strings.TrimSpace(m[1]), `"'`)
		if !strings.HasPrefix(target, "#") {
			return true
		}
	}
	return false
}

// SanitizeSVGForExport strictly validates and allowlist-sanitizes inline SVG markup
// for safe embedding inside standalone HTML and PDF exports.
func SanitizeSVGForExport(raw string) (string, bool) {
	cleaned := strings.TrimSpace(raw)
	for cleaned != "" {
		next := svgXMLDeclRe.ReplaceAllString(cleaned, "")
		if next == cleaned {
			break
		}
		cleaned = next
	}
	if cleaned == "" || !strings.HasPrefix(strings.ToLower(cleaned), "<svg") {
		return "", false
	}

	dec := xml.NewDecoder(strings.NewReader(cleaned))
	dec.Strict = true

	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)

	type stackEntry struct {
		canonical string
		action    string // "emit" | "unwrap" | "skip"
	}
	var stack []stackEntry
	skipDepth := 0
	sawRoot := false
	styleDepth := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}

		switch t := tok.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			lowName := strings.ToLower(t.Name.Local)
			if !sawRoot {
				if lowName != "svg" {
					return "", false
				}
				sawRoot = true
			}
			if lowName == "a" {
				stack = append(stack, stackEntry{canonical: "a", action: "unwrap"})
				continue
			}
			canon, allowed := allowedSVGElements[lowName]
			if !allowed {
				skipDepth = 1
				continue
			}

			var outAttrs []xml.Attr
			needsXLinkNS := false
			hasXMLNS := false
			for _, a := range t.Attr {
				attrLocal := strings.ToLower(a.Name.Local)
				attrSpace := a.Name.Space
				if strings.HasPrefix(attrLocal, "on") || attrLocal == "srcdoc" || attrLocal == "formaction" {
					continue
				}
				if attrLocal == "xmlns" && attrSpace == "" {
					if canon == "svg" && len(stack) == 0 {
						hasXMLNS = true
						outAttrs = append(outAttrs, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: svgNamespace})
					}
					continue
				}
				if attrSpace == "xmlns" && attrLocal == "xlink" {
					if canon == "svg" && len(stack) == 0 {
						outAttrs = append(outAttrs, xml.Attr{Name: xml.Name{Local: "xmlns:xlink"}, Value: xlinkNamespace})
					}
					continue
				}
				if attrSpace == "xmlns" {
					continue
				}
				// Reconstruct safe qualified attribute name
				qualName := a.Name.Local
				if attrSpace == xlinkNamespace || strings.EqualFold(attrSpace, "xlink") {
					qualName = "xlink:" + a.Name.Local
					if attrLocal == "href" {
						needsXLinkNS = true
					}
				} else if attrSpace == "http://www.w3.org/XML/1998/namespace" || strings.EqualFold(attrSpace, "xml") {
					qualName = "xml:" + a.Name.Local
				} else if attrSpace != "" && attrSpace != svgNamespace {
					continue
				}

				val := a.Value
				if attrLocal == "href" {
					if !strings.HasPrefix(strings.TrimSpace(val), "#") {
						continue
					}
				} else if attrLocal == "style" {
					val = sanitizeSVGCSS(val)
					if strings.TrimSpace(val) == "" {
						continue
					}
				} else if svgURLCheckAttrNames[attrLocal] && hasUnsafeSVGURLRef(val) {
					continue
				}
				outAttrs = append(outAttrs, xml.Attr{Name: xml.Name{Local: qualName}, Value: val})
			}

			if canon == "svg" && len(stack) == 0 && !hasXMLNS {
				outAttrs = append([]xml.Attr{{Name: xml.Name{Local: "xmlns"}, Value: svgNamespace}}, outAttrs...)
			}
			if needsXLinkNS && !(canon == "svg" && len(stack) == 0) {
				outAttrs = append(outAttrs, xml.Attr{Name: xml.Name{Local: "xmlns:xlink"}, Value: xlinkNamespace})
			}

			if err := enc.EncodeToken(xml.StartElement{Name: xml.Name{Local: canon}, Attr: outAttrs}); err != nil {
				return "", false
			}
			stack = append(stack, stackEntry{canonical: canon, action: "emit"})
			if canon == "style" {
				styleDepth++
			}

		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.action == "emit" {
				if top.canonical == "style" && styleDepth > 0 {
					styleDepth--
				}
				if err := enc.EncodeToken(xml.EndElement{Name: xml.Name{Local: top.canonical}}); err != nil {
					return "", false
				}
			}

		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			text := string(t)
			if styleDepth > 0 {
				text = sanitizeSVGCSS(text)
			}
			if err := enc.EncodeToken(xml.CharData(text)); err != nil {
				return "", false
			}
		}
	}

	if !sawRoot || len(stack) != 0 || skipDepth != 0 {
		return "", false
	}
	if err := enc.Flush(); err != nil {
		return "", false
	}
	out := strings.TrimSpace(buf.String())
	if out == "" {
		return "", false
	}
	return out, true
}
