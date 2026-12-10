package updater

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"text/template"

	"gopkg.in/yaml.v3"
)

// goreleaserConfig holds the parts of .goreleaser.yaml that decide which
// release assets exist and what they are called. The updater downloads assets
// by name, so it must agree with these fields.
type goreleaserConfig struct {
	ProjectName string `yaml:"project_name"`
	Builds      []struct {
		Goos   []string `yaml:"goos"`
		Goarch []string `yaml:"goarch"`
	} `yaml:"builds"`
	Archives []struct {
		Format          string   `yaml:"format"`
		Formats         []string `yaml:"formats"`
		NameTemplate    string   `yaml:"name_template"`
		FormatOverrides []struct {
			Goos    string   `yaml:"goos"`
			Format  string   `yaml:"format"`
			Formats []string `yaml:"formats"`
		} `yaml:"format_overrides"`
	} `yaml:"archives"`
}

func firstFormat(format string, formats []string) string {
	if format != "" {
		return format
	}
	if len(formats) > 0 {
		return formats[0]
	}
	return ""
}

// goreleaserAssetNames renders the archive names .goreleaser.yaml publishes
// for one release version.
func goreleaserAssetNames(t *testing.T, version string) []string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	var cfg goreleaserConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse .goreleaser.yaml: %v", err)
	}
	if len(cfg.Builds) != 1 || len(cfg.Archives) != 1 {
		t.Fatalf(".goreleaser.yaml has %d builds and %d archives; the updater assumes exactly one of each", len(cfg.Builds), len(cfg.Archives))
	}

	project := cfg.ProjectName
	if project == "" {
		project = "nuther"
	}
	archive := cfg.Archives[0]
	nameTmpl, err := template.New("name").Option("missingkey=error").Parse(strings.TrimSpace(archive.NameTemplate))
	if err != nil {
		t.Fatalf("parse archive name_template: %v", err)
	}

	var names []string
	for _, goos := range cfg.Builds[0].Goos {
		format := firstFormat(archive.Format, archive.Formats)
		for _, override := range archive.FormatOverrides {
			if override.Goos == goos {
				format = firstFormat(override.Format, override.Formats)
			}
		}
		for _, goarch := range cfg.Builds[0].Goarch {
			var name strings.Builder
			fields := map[string]string{
				"ProjectName": project,
				"Version":     strings.TrimPrefix(version, "v"),
				"Os":          goos,
				"Arch":        goarch,
			}
			if err := nameTmpl.Execute(&name, fields); err != nil {
				t.Fatalf("render archive name_template for %s/%s: %v", goos, goarch, err)
			}
			names = append(names, name.String()+"."+format)
		}
	}
	slices.Sort(names)
	return names
}

// supportedAssetNames lists the archive names assetNameFor produces for every
// platform the updater supports.
func supportedAssetNames(version string) []string {
	oses := []string{"darwin", "linux", "windows"}
	arches := []string{"amd64", "arm64"}
	var names []string
	for _, goos := range oses {
		for _, goarch := range arches {
			names = append(names, assetNameFor(version, goos, goarch))
		}
	}
	slices.Sort(names)
	return names
}

func TestSupportedAssetNamesMatchGoreleaser(t *testing.T) {
	want := goreleaserAssetNames(t, "v1.2.3")
	got := supportedAssetNames("v1.2.3")
	if !slices.Equal(got, want) {
		t.Fatalf("updater asset names drifted from .goreleaser.yaml; update assetNameFor and supportedAssetNames together with the release config\nupdater:    %v\ngoreleaser: %v", got, want)
	}
}
