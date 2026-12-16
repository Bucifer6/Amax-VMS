package onvif

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// ttNS is the ONVIF schema namespace, written with the tt prefix every
// request declares.
const ttNS = "http://www.onvif.org/ver10/schema"

// rawElement is an XML element read as it came, to send back to the
// camera unchanged: a part of a configuration the server doesn't use but
// must not drop when it writes the configuration back.
type rawElement struct {
	XMLName xml.Name
	Attrs   []xml.Attr   `xml:",any,attr"`
	Text    string       `xml:",chardata"`
	Nodes   []rawElement `xml:",any"`
}

// write writes the element. The camera's own namespace prefixes aren't
// declared in the server's request, so names in the ONVIF schema are
// written with tt and others with a namespace declaration of their own;
// defaultNS is the default namespace where it is written.
func (e rawElement) write(b *strings.Builder, defaultNS string) {
	name := e.XMLName.Local
	space := e.XMLName.Space
	if space == ttNS {
		name = "tt:" + name
	}
	b.WriteString("<" + name)
	if space != ttNS && space != defaultNS {
		b.WriteString(` xmlns="` + xmlEscape(space) + `"`)
		defaultNS = space
	}
	n := 0
	for _, a := range e.Attrs {
		switch {
		case a.Name.Space == "xmlns", a.Name.Space == "" && a.Name.Local == "xmlns":
			// The camera's declarations; the server writes its own.
		case a.Name.Space == "":
			b.WriteString(" " + a.Name.Local + `="` + xmlEscape(a.Value) + `"`)
		case a.Name.Space == ttNS:
			b.WriteString(" tt:" + a.Name.Local + `="` + xmlEscape(a.Value) + `"`)
		default:
			n++
			p := "a" + strconv.Itoa(n)
			b.WriteString(" xmlns:" + p + `="` + xmlEscape(a.Name.Space) + `" ` + p + ":" + a.Name.Local + `="` + xmlEscape(a.Value) + `"`)
		}
	}
	b.WriteString(">")
	if len(e.Nodes) == 0 || strings.TrimSpace(e.Text) != "" {
		b.WriteString(xmlEscape(e.Text))
	}
	for _, c := range e.Nodes {
		c.write(b, defaultNS)
	}
	b.WriteString("</" + name + ">")
}
