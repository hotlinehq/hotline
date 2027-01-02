package proxyconfig

import (
	"fmt"
	"strings"
)

// place is where a part of the config is: the keys and list indexes that
// lead to it from the top.
type place []any

// String is the place as problems and warnings show it, such as
// exporters[0].otlp.endpoint.
func (p place) String() string {
	var text strings.Builder
	for i, step := range p {
		switch index, isIndex := step.(int); {
		case isIndex:
			fmt.Fprintf(&text, "[%d]", index)
		case i == 0:
			fmt.Fprint(&text, step)
		default:
			fmt.Fprintf(&text, ".%s", step)
		}
	}
	return text.String()
}

// first is the section of the config the part is in, nil at the top.
func (p place) first() any {
	if len(p) == 0 {
		return nil
	}
	return p[0]
}

// last is the key or index of the part itself, nil at the top.
func (p place) last() any {
	if len(p) == 0 {
		return nil
	}
	return p[len(p)-1]
}
