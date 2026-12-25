package skills

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedCatalogMatchesSkillSources(t *testing.T) {
	entries, err := List()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"laicai-audit", "laicai-customer", "laicai-dishes", "laicai-labor", "laicai-operations", "laicai-shared"}
	var names []string
	references := regexp.MustCompile(`\]\(([^)]+)\)`)
	for _, entry := range entries {
		names = append(names, entry.Name)
		if !slices.Contains(entry.Files, "SKILL.md") || entry.Description == "" {
			t.Fatal(entry)
		}
		var sources []string
		err := fs.WalkDir(os.DirFS(entry.Name), ".", func(rel string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if info, err := d.Info(); err != nil || info.Mode().Perm()&0111 != 0 {
				t.Fatalf("unexpected executable or unreadable source: %s", rel)
			}
			if !d.Type().IsRegular() || !strings.HasSuffix(rel, ".md") {
				t.Fatalf("non-document asset: %s/%s", entry.Name, rel)
			}
			sources = append(sources, rel)
			name := path.Join(entry.Name, rel)
			doc, err := docs.ReadFile(name)
			if err != nil {
				return err
			}
			if rel == "SKILL.md" {
				content := strings.ReplaceAll(string(doc), "\r\n", "\n")
				if !strings.HasPrefix(content, "---\nname: "+entry.Name+"\n") || !strings.Contains(content, "\n---\n\n# ") {
					t.Fatalf("malformed metadata: %s", name)
				}
			}
			for _, link := range references.FindAllStringSubmatch(string(doc), -1) {
				if !fs.ValidPath(link[1]) || !slices.Contains(entry.Files, link[1]) {
					t.Fatalf("invalid relative reference in %s: %s", name, link[1])
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sources, entry.Files) {
			t.Fatalf("catalog drift: %s: sources=%v embedded=%v", entry.Name, sources, entry.Files)
		}
	}
	if !slices.Equal(names, want) {
		t.Fatalf("Skill set: %v", names)
	}
}
