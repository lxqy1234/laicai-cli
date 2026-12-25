// Package skills contains the read-only Skill sources shipped with the CLI.
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Only documentation is bundled. Neither host directories nor 1.x assets are build inputs.
//
//go:embed all:laicai-*
var docs embed.FS

var skillPath = regexp.MustCompile(`^laicai-[a-z][a-z0-9-]*/(?:SKILL\.md|(?:references|assets)/(?:[a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.md)$`)

// The four reference-only domains remain discoverable via skills list.
func Pilot(name string) bool { return name == "laicai-shared" || name == "laicai-operations" }

func ValidPath(name string) bool { return fs.ValidPath(name) && skillPath.MatchString(name) }

func ValidDocument(name string, data []byte) bool {
	return ValidPath(name) && len(data) > 0 && len(data) <= 1<<20 &&
		utf8.Valid(data) && !strings.ContainsRune(string(data), 0)
}

func Documents() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(docs, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := docs.ReadFile(name)
		if err != nil || !entry.Type().IsRegular() || !ValidDocument(name, data) {
			return fmt.Errorf("不支持的 Skill 文件：%s", name)
		}
		out[name] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	for file := range out {
		name, _, _ := strings.Cut(file, "/")
		if out[name+"/SKILL.md"] == nil {
			return nil, fmt.Errorf("缺少 Skill 入口：%s", name)
		}
	}
	return out, nil
}

type Info struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Files       []string `json:"files"`
}

// List discovers entries and records paths relative to each Skill, not per-host file maps.
func List() ([]Info, error) {
	files, err := Documents()
	if err != nil {
		return nil, err
	}
	entries, err := fs.Glob(docs, "*/SKILL.md")
	if err != nil {
		return nil, err
	}
	var list []Info
	for _, entry := range entries {
		content, err := docs.ReadFile(entry)
		if err != nil {
			return nil, err
		}
		name := path.Dir(entry)
		// The bundled sources use a single-line name and description, not arbitrary YAML.
		front, _, _ := strings.Cut(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n---\n")
		var description, declared string
		for _, line := range strings.Split(front, "\n") {
			key, value, _ := strings.Cut(line, ": ")
			switch key {
			case "name":
				declared = value
			case "description":
				description = value
			}
		}
		if declared != name || description == "" {
			return nil, fmt.Errorf("Skill 声明与目录不符：%s", entry)
		}
		info := Info{Name: name, Description: description}
		for file := range files {
			if rel, ok := strings.CutPrefix(file, name+"/"); ok {
				info.Files = append(info.Files, rel)
			}
		}
		slices.Sort(info.Files)
		list = append(list, info)
	}
	return list, nil
}
