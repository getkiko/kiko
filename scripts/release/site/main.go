// Command site writes the Kiko download and documentation page published
// to the repository's GitHub Pages: one page with a platform picker
// whose install, upgrade and uninstall commands copy with a click, in
// English at the root and in Simplified and Traditional Chinese under
// zh-Hans/ and zh-Hant/.
//
//	go run ./scripts/release/site -repo owner/kiko -version 0.3.0 -o build/site
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed index.html.tmpl
var indexTemplate string

// locales are the page's texts, a JSON object per language.
//
//go:embed locales
var locales embed.FS

// languages are the page's languages: English at the root, the others in
// a directory each.
var languages = []string{"en", "zh-Hans", "zh-Hant"}

// assets are the icons the page links to, written beside it.
//
//go:embed assets
var assets embed.FS

var page = template.Must(template.New("index").Parse(indexTemplate))

var (
	repoPattern    = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
)

// Site is what the page shows: the repository the releases are in and
// the version it was generated for.
type Site struct {
	Repo    string
	Version string
}

func (s Site) validate() error {
	if !repoPattern.MatchString(s.Repo) {
		return fmt.Errorf("repository must be owner/name: %q", s.Repo)
	}
	if !versionPattern.MatchString(s.Version) {
		return fmt.Errorf("version must be x.y.z: %q", s.Version)
	}
	return nil
}

// Latest is the directory of the latest release's files, which the
// install scripts and the upgrade commands read.
func (s Site) Latest() string {
	return "https://github.com/" + s.Repo + "/releases/latest/download"
}

// Download is the URL of one file of this version's release.
func (s Site) Download(name string) string {
	return "https://github.com/" + s.Repo + "/releases/download/v" + s.Version + "/" + name
}

func (s Site) Releases() string { return "https://github.com/" + s.Repo + "/releases" }

// The names mygo build gives the installers, after the app's slug.
func (s Site) DMG(arch string) string { return s.Download("kiko-" + s.Version + "-" + arch + ".dmg") }
func (s Site) Installer(arch string) string {
	return s.Download("kiko-setup-" + s.Version + "-" + arch + ".exe")
}
func (s Site) ServerArchive(arch string) string {
	return s.Download("kiko-server-linux-" + arch + ".tar.gz")
}

// Page is the site's page in one language.
type Page struct {
	Site
	Lang  string
	texts map[string]string
}

// LangLink is the page in a language, for the language menu and the
// alternate links.
type LangLink struct {
	Tag, Name, URL string
	// Path is the page's address from this one, for the menu.
	Path    string
	Current bool
}

// T is the page's text of key, which may hold markup of our own.
func (p Page) T(key string) (template.HTML, error) {
	text, ok := p.texts[key]
	if !ok {
		return "", fmt.Errorf("%s: no text %q", p.Lang, key)
	}
	return template.HTML(text), nil
}

// Base leads the paths of the assets, which the root directory holds.
func (p Page) Base() string {
	if p.Lang == "en" {
		return ""
	}
	return "../"
}

// Root is the address of the English page.
func (p Page) Root() string { return "https://" + p.pagesHost() + "/" }

func (p Page) pagesHost() string {
	owner, name, _ := strings.Cut(p.Repo, "/")
	return owner + ".github.io/" + name
}

// Langs links the page in each language.
func (p Page) Langs() []LangLink {
	var out []LangLink
	for _, tag := range languages {
		texts, _ := loadTexts(tag)
		url := p.Root()
		if tag != "en" {
			url += tag + "/"
		}
		path := p.Base()
		if tag != "en" {
			path += tag + "/"
		}
		if path == "" {
			path = "./"
		}
		out = append(out, LangLink{Tag: tag, Name: texts["langName"], URL: url, Path: path, Current: tag == p.Lang})
	}
	return out
}

func loadTexts(lang string) (map[string]string, error) {
	data, err := locales.ReadFile("locales/" + lang + ".json")
	if err != nil {
		return nil, err
	}
	var texts map[string]string
	return texts, json.Unmarshal(data, &texts)
}

func render(w io.Writer, s Site, lang string) error {
	if err := s.validate(); err != nil {
		return err
	}
	texts, err := loadTexts(lang)
	if err != nil {
		return err
	}
	return page.Execute(w, Page{Site: s, Lang: lang, texts: texts})
}

func main() {
	var s Site
	var out string
	flag.StringVar(&s.Repo, "repo", "", "repository that hosts the releases, as owner/name")
	flag.StringVar(&s.Version, "version", "", "version, such as 0.3.0")
	flag.StringVar(&out, "o", "build/site", "output directory")
	flag.Parse()
	if err := write(out, s); err != nil {
		log.Fatal(err)
	}
}

func write(out string, s Site) error {
	if out == "" {
		return errors.New("missing output directory")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, lang := range languages {
		dir := out
		if lang != "en" {
			dir = filepath.Join(out, lang)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		f, err := os.Create(filepath.Join(dir, "index.html"))
		if err != nil {
			return err
		}
		if err := render(f, s, lang); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	entries, err := assets.ReadDir("assets")
	if err != nil {
		return err
	}
	for _, e := range entries {
		data, err := assets.ReadFile("assets/" + e.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, e.Name()), data, 0o644); err != nil {
			return err
		}
	}
	// GitHub Pages serves the files as they are, without Jekyll.
	return os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644)
}
