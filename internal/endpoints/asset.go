package endpoints

import (
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nivekalara237/local-registry/internal/storage"
)

type AssetPath struct {
	Provider      string `json:"provider"`
	ArtifactPath  string `json:"artifact_path"`
	MetadataPath  string `json:"metadata_path"`
	ChecksumsPath string `json:"checksums_path"`
}
type AssetContents struct {
	Provider      string `json:"provider"`
	ArtifactJson  string `json:"artifacts_json"`
	MetadataJson  string `json:"metadata_json"`
	ChecksumsText string `json:"checksums_text"`
}

type Asset struct {
}

func (a *Asset) FindAssetPaths(rootDir string) ([]AssetPath, error) {
	paths, err := a.FindAssetPathsIn(context.TODO(), storage.NewDisk(rootDir), "")
	if err != nil {
		return nil, err
	}
	abs := func(key string) string {
		if key == "" {
			return ""
		}
		return filepath.Join(rootDir, filepath.FromSlash(key))
	}
	for i := range paths {
		p := &paths[i]
		if p.Provider == "." { // files right under rootDir
			p.Provider = filepath.Base(rootDir)
		}
		p.ArtifactPath, p.MetadataPath, p.ChecksumsPath = abs(p.ArtifactPath), abs(p.MetadataPath), abs(p.ChecksumsPath)
	}
	return paths, nil
}

func (a *Asset) FindAssetContents(rootDir string) ([]AssetContents, error) {
	contents, err := a.FindAssetContentsIn(context.TODO(), storage.NewDisk(rootDir), "")
	for i := range contents {
		if contents[i].Provider == "." { // files right under rootDir
			contents[i].Provider = filepath.Base(rootDir)
		}
	}
	return contents, err
}

// FindAssetPathsIn is FindAssetPaths on the keys under prefix in b; the paths it returns are keys.
func (a *Asset) FindAssetPathsIn(ctx context.Context, b storage.AbstractBackend, prefix string) ([]AssetPath, error) {
	byDir := make(map[string]*AssetPath)
	entry := func(dir string) *AssetPath {
		e, ok := byDir[dir]
		if !ok {
			e = &AssetPath{Provider: path.Base(dir)}
			byDir[dir] = e
		}
		return e
	}
	err := b.Walk(ctx, prefix, func(key string, e storage.Entry) error {
		dir := path.Dir(key)
		switch {
		case e.Name == "artifacts.json":
			entry(dir).ArtifactPath = key
		case e.Name == "metadata.json":
			entry(dir).MetadataPath = key
		case strings.HasSuffix(strings.ToLower(e.Name), "_checksums.txt"):
			entry(dir).ChecksumsPath = key
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("Asset-Path: %w", err)
	}
	out := make([]AssetPath, 0, len(byDir))
	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		out = append(out, *byDir[dir])
	}
	return out, nil
}

// FindAssetContentsIn is FindAssetContents on the keys under prefix in b.
func (a *Asset) FindAssetContentsIn(ctx context.Context, b storage.AbstractBackend, prefix string) ([]AssetContents, error) {
	paths, err := a.FindAssetPathsIn(ctx, b, prefix)
	if err != nil {
		return nil, err
	}
	read := func(key string) string {
		data, _ := b.Get(ctx, key)
		return string(data)
	}
	var out []AssetContents
	for _, p := range paths {
		c := AssetContents{Provider: p.Provider}
		if p.ArtifactPath != "" {
			c.ArtifactJson = read(p.ArtifactPath)
		}
		if p.MetadataPath != "" {
			c.MetadataJson = read(p.MetadataPath)
		}
		if p.ChecksumsPath != "" {
			c.ChecksumsText = read(p.ChecksumsPath)
		}
		out = append(out, c)
	}
	return out, nil
}
