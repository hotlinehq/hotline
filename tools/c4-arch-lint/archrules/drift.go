package archrules

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
)

const driftHeader = `// Built by "make arch-rules" from "go list" of src/hotline-proxy. Do not edit
// by hand. The diff "code" holds what the Go code imports that packages.c4 does
// not show (add), and the arrows there that no code uses (remove). Pick it in
// the panel at the top right of a view to see it. "make arch-rules" fails while
// the diff holds anything: change the code or the model until it is empty.
`

// goPackage is one package as "go list -json" writes it.
type goPackage struct {
	ImportPath string
	Imports    []string
}

// arrow is one import between two packages, by their element ids.
type arrow struct {
	from, to string
}

// Drift compares the import arrows of the model with what the Go code
// imports, from the output of "go list -json" (for one system or several,
// one after another). It returns a .c4 file with a LikeC4 model diff named
// code: add holds the imports the model lacks, remove the arrows no code
// uses, so the compare view shows the difference as a picture. differences
// says the same in words, and is empty when the two agree.
func Drift(export, goList []byte, module fs.FS) (file []byte, differences []string, err error) {
	model, err := readProject(export)
	if err != nil {
		return nil, nil, err
	}
	folders, err := goFolders(module)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the Go module: %w", err)
	}
	modulePath, err := readModulePath(module)
	if err != nil {
		return nil, nil, err
	}
	names, paths, _ := packages(model.Elements, folders)
	ids := map[string]string{} // folder to element id
	for id, name := range names {
		ids[paths[name]] = id
	}
	code, err := codeArrows(goList, modulePath, ids)
	if err != nil {
		return nil, nil, err
	}
	drawn := map[arrow]bool{}
	for _, r := range model.Relations {
		if r.Kind == "imports" {
			drawn[arrow{r.Source.Model, r.Target.Model}] = true
		}
	}
	var add, remove []arrow
	for a := range code {
		if !drawn[a] {
			add = append(add, a)
			differences = append(differences, fmt.Sprintf("%s imports %s in the code, but the model has no arrow", names[a.from], names[a.to]))
		}
	}
	for a := range drawn {
		if !code[a] {
			remove = append(remove, a)
			differences = append(differences, fmt.Sprintf("the model lets %s import %s, but no code does", names[a.from], names[a.to]))
		}
	}
	slices.Sort(differences)
	return renderDrift(add, remove), differences, nil
}

// codeArrows reads the imports between the module's own packages that the
// model has, keyed by element ids. An import of a package the model lacks
// is left out: Build already refuses that folder.
func codeArrows(goList []byte, modulePath string, ids map[string]string) (map[arrow]bool, error) {
	arrows := map[arrow]bool{}
	decoder := json.NewDecoder(bytes.NewReader(goList))
	for {
		var p goPackage
		err := decoder.Decode(&p)
		if errors.Is(err, io.EOF) {
			return arrows, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading the go list output: %w", err)
		}
		from, ok := ids[strings.TrimPrefix(p.ImportPath, modulePath+"/")]
		if !ok {
			continue
		}
		for _, imported := range p.Imports {
			folder, inModule := strings.CutPrefix(imported, modulePath+"/")
			if to, known := ids[folder]; inModule && known {
				arrows[arrow{from, to}] = true
			}
		}
	}
}

func readModulePath(module fs.FS) (string, error) {
	goMod, err := fs.ReadFile(module, "go.mod")
	if err != nil {
		return "", fmt.Errorf("reading go.mod: %w", err)
	}
	lines := bufio.NewScanner(bytes.NewReader(goMod))
	for lines.Scan() {
		if path, found := strings.CutPrefix(strings.TrimSpace(lines.Text()), "module "); found {
			return strings.TrimSpace(path), nil
		}
	}
	return "", fmt.Errorf("reading go.mod: %w", errNoModule)
}

var errNoModule = errors.New("no module line")

func renderDrift(add, remove []arrow) []byte {
	var b strings.Builder
	b.WriteString(driftHeader)
	if len(add) == 0 && len(remove) == 0 {
		return []byte(b.String())
	}
	b.WriteString("\ndiff code 'Where the Go code differs from the model' {\n")
	writeArrows(&b, "add", add)
	writeArrows(&b, "remove", remove)
	b.WriteString("}\n")
	return []byte(b.String())
}

func writeArrows(b *strings.Builder, block string, arrows []arrow) {
	if len(arrows) == 0 {
		return
	}
	slices.SortFunc(arrows, func(x, y arrow) int {
		return strings.Compare(x.from+" "+x.to, y.from+" "+y.to)
	})
	fmt.Fprintf(b, "  %s {\n", block)
	for _, a := range arrows {
		fmt.Fprintf(b, "    %s -[imports]-> %s\n", a.from, a.to)
	}
	b.WriteString("  }\n")
}
