package otabuild

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// applyCodeRunOverlay layers one staged skin-event run's client tree (src/ and
// patches/) over the client package. The whole table file replaces anything at
// its path; every patch is a replace_exact pinned to the stock source and
// applies to the output of the patches before it.
func applyCodeRunOverlay(root string, source stockSource, files map[string][]byte) error {
	if root == "" {
		return nil
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: the code run overlay %q is not a directory", ErrInvalidInput, root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("%w: code run overlay: %v", ErrInvalidInput, err)
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "src", "patches":
		default:
			return fmt.Errorf("%w: the code run overlay has an unexpected entry %q", ErrInvalidInput, entry.Name())
		}
		if !entry.IsDir() {
			return fmt.Errorf("%w: the code run overlay %q is not a directory", ErrInvalidInput, entry.Name())
		}
	}
	sourceTree := filepath.Join(root, "src")
	if err := collectOverlaySource(sourceTree, files); err != nil {
		return err
	}
	return applyRunPatches(filepath.Join(root, "patches"), source, files)
}

func collectOverlaySource(sourceTree string, files map[string][]byte) error {
	info, err := os.Stat(sourceTree)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: the run source %q is not a directory", ErrInvalidInput, sourceTree)
	}
	return filepath.WalkDir(sourceTree, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %q in the run overlay", ErrInvalidInput, filePath)
		}
		relative, err := filepath.Rel(sourceTree, filePath)
		if err != nil {
			return err
		}
		clientPath := filepath.ToSlash(relative)
		if !safeClientPath(clientPath) || forbiddenFromPackage(clientPath) {
			return fmt.Errorf("%w: unsafe run client path %q", ErrInvalidInput, clientPath)
		}
		if isEnginePath(clientPath) {
			return fmt.Errorf("%w: the run overlay cannot replace the battle engine path %q", ErrInvalidInput, clientPath)
		}
		content, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		files[clientPath] = content
		return nil
	})
}

func applyRunPatches(patchesRoot string, source stockSource, files map[string][]byte) error {
	entries, err := os.ReadDir(patchesRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: run patches: %v", ErrInvalidInput, err)
	}
	base := make(map[string][]byte, len(files))
	for clientPath, content := range files {
		base[clientPath] = content
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			if isDocumentationFile(entry) {
				continue
			}
			return fmt.Errorf("%w: unexpected entry %q in the run patches", ErrInvalidPatch, entry.Name())
		}
		target, content, err := applyPatchDirectory(filepath.Join(patchesRoot, entry.Name()), source, base)
		if err != nil {
			return fmt.Errorf("otabuild: run patch %s: %w", entry.Name(), err)
		}
		if isEnginePath(target) {
			return fmt.Errorf("%w: the run overlay cannot patch the battle engine path %q", ErrInvalidInput, target)
		}
		files[target] = content
		base[target] = content
	}
	return nil
}

// readAssetsRunOverlay reads the staged run's res tree into catalogue paths
// (res/web/...), keyed exactly as the stock catalogue names them.
func readAssetsRunOverlay(root string) (map[string][]byte, error) {
	if root == "" {
		return nil, nil
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: the assets run overlay %q is not a directory", ErrInvalidInput, root)
	}
	overlay := make(map[string][]byte)
	err = filepath.WalkDir(root, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %q in the assets run overlay", ErrInvalidInput, filePath)
		}
		relative, err := filepath.Rel(root, filePath)
		if err != nil {
			return err
		}
		relativePath := filepath.ToSlash(relative)
		if !strings.HasPrefix(relativePath, "web/") {
			return fmt.Errorf("%w: the assets overlay path %q is not under web/", ErrInvalidInput, relativePath)
		}
		catalogPath := path.Join("res", relativePath)
		content, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		overlay[catalogPath] = content
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(overlay) == 0 {
		return nil, fmt.Errorf("%w: the assets run overlay is empty", ErrInvalidInput)
	}
	return overlay, nil
}

// applyAssetsRunOverlay replaces the stock bytes of every overlaid catalogue
// path and keeps the sidecar and lazy map consistent with the new bytes.
func applyAssetsRunOverlay(files []assetFile, overlay map[string][]byte) ([]assetFile, error) {
	for catalogPath, content := range overlay {
		normalized := normalizeCatalogPath(catalogPath)
		archiveName, err := bulkArchiveName(normalized)
		if err != nil {
			return nil, err
		}
		relative := strings.TrimPrefix(normalized, "res/")
		kept := files[:0]
		for _, file := range files {
			if file.archiveName != archiveName {
				kept = append(kept, file)
			}
		}
		files = append(kept, assetFile{
			content: content, relative: relative, catalogPath: normalized, archiveName: archiveName,
			size: int64(len(content)), md5: md5Hex(content),
		})
	}
	return files, nil
}

// runStampOf validates an input's run stamp.
func runStampOf(input Input) error {
	if input.Run == nil {
		if input.CodeRunOverlay != "" || input.AssetsRunOverlay != "" {
			return fmt.Errorf("%w: a run overlay needs a run stamp", ErrInvalidInput)
		}
		return nil
	}
	if err := input.Run.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return nil
}
