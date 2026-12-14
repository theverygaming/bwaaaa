package store

import "os"
import "path"
import "path/filepath"
import "errors"
import "encoding/base32"
import "io"
import "fmt"
import "crypto/sha256"
import "hash"
import "encoding/binary"
import "bwaaaa/bwaaaa/derivation"
import "io/fs"
import "bwaaaa/bwaaaa/recipe"

type Store struct {
	basePath string
}

// hash suitable for things that belong into the store (returns the hasher it created, either you call Sum(nil) on it right away, or you hash extra things!)
// similar general idea to Nix NAR
func Hash(path string) (hash.Hash, error) {
	hasher := sha256.New()
	if err := hashInt(path, "", hasher); err != nil {
		return nil, err
	}
	return hasher, nil
}

func hashInt(basePath string, archivePath string, hasher hash.Hash) error {
	fullPath := path.Join(basePath, archivePath)
	fullStat, err := os.Lstat(fullPath)
	if err != nil {
		return err
	}
	hashFile := func (basePath string, archivePath string, fullStat os.FileInfo, hasher hash.Hash) error {
		fullPath := path.Join(basePath, archivePath)
		switch mode := fullStat.Mode(); {
		case mode.IsRegular():
			descStr := archivePath + "RegularFile"
			if isExecutable(fullStat.Mode()) {
				descStr += "Executable"
			}

			in, err := os.Open(fullPath)
			if err != nil {
				return err
			}
			defer in.Close()

			if err := binary.Write(hasher, binary.LittleEndian, uint64(len(descStr))); err != nil {
				return err
			}
			if _, err := io.WriteString(hasher, descStr); err != nil {
				return err
			}

			if err := binary.Write(hasher, binary.LittleEndian, uint64(fullStat.Size())); err != nil {
				return err
			}
			if _, err := io.Copy(hasher, in); err != nil {
				return err
			}

			return nil
		case mode & fs.ModeSymlink != 0:
			descStr := archivePath + "Symlink"

			linkDest, err := os.Readlink(fullPath)
			if err != nil {
				return err
			}
			descStr += linkDest

			if err := binary.Write(hasher, binary.LittleEndian, uint64(len(descStr))); err != nil {
				return err
			}
			if _, err := io.WriteString(hasher, descStr); err != nil {
				return err
			}

			return nil
		default:
			return fmt.Errorf("hashFile unsupported mode: %v", fullStat.Mode())
		}
	}
	if fullStat.Mode().IsDir() {
		// Why does this work? ReadDir sorts entries by name!
		entries, err := os.ReadDir(fullPath)
		if err != nil {
			return err
		}
		descStr := archivePath + "Directory"
		if err := binary.Write(hasher, binary.LittleEndian, uint64(len(descStr))); err != nil {
			return err
		}
		if _, err := io.WriteString(hasher, descStr); err != nil {
			return err
		}
		if err := binary.Write(hasher, binary.LittleEndian, uint64(len(entries))); err != nil {
				return err
			}
		for _, entry := range entries {
			archivePathF := path.Join(archivePath, entry.Name())
			fullPathF := path.Join(basePath, archivePathF)

			fullFStat, err := os.Lstat(fullPathF)
			if err != nil {
				return err
			}

			if fullFStat.Mode().IsDir() {
				if err := hashInt(basePath, archivePathF, hasher); err != nil {
					return err
				}
			} else {
				if err := hashFile(basePath, archivePathF, fullFStat, hasher); err != nil {
					return err
				}
			}
		}
		return nil
	} else {
		return hashFile(basePath, archivePath, fullStat, hasher)
	}
	return nil
}

func New(basePath string) (*Store, error) {
	abspath, err := filepath.Abs(basePath)
	if err != nil {
		return nil, err
	}
	st := &Store{basePath: abspath}
	if st.check() != nil {
		if err := storeInit(st.basePath); err != nil {
			return nil, err
		}
		if err := st.check(); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func isExecutable(mode os.FileMode) bool {
	return (mode.Perm() & ((1 << 0) | (1 << 3) | (1 << 6))) != 0
}

func copyToStore(src string, dst string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("copyToStore: %w", err)
		}
	}()
	// with help from https://stackoverflow.com/a/56314145 - Posted by Oleg Neumyvakin, modified by community. See post 'Timeline' for change history - Retrieved 2026-11-20, License - CC BY-SA 4.0
	srcStat, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("copyToStore: src lstat error: %w", err)
	}
	copyFile := func (src string, dst string, srcStat os.FileInfo) error {
		switch mode := srcStat.Mode(); {
		case mode.IsRegular():
			var dstPerm os.FileMode = 0444 // r--r--r--
			// executable?
			if isExecutable(srcStat.Mode()) {
				dstPerm = 0555 // r-xr-xr-x
			}

			out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE, dstPerm)
			if err != nil {
				return fmt.Errorf("copyToStore: dst open error: %w", err)
			}
			defer out.Close()

			in, err := os.Open(src)
			if err != nil {
				return fmt.Errorf("copyToStore: src open error: %w", err)
			}
			defer in.Close()

			_, err = io.Copy(out, in)
			if err != nil {
				return fmt.Errorf("copyToStore: copy (%s -> %s) error: %w", src, dst, err)
			}

			return nil
		case mode & fs.ModeSymlink != 0:
			linkDest, err := os.Readlink(src)
			if err != nil {
				return fmt.Errorf("copyToStore: readlink error: %w", err)
			}
			if err := os.Symlink(linkDest, dst); err != nil {
				return fmt.Errorf("copyToStore: link creation error: %w", err)
			}

			return nil
		default:
			return fmt.Errorf("copyFile unsupported mode: %v", srcStat.Mode())
		}
	}
	if srcStat.Mode().IsDir() {
		entries, err := os.ReadDir(src)
		if err != nil {
			return fmt.Errorf("copyToStore: dir read error: %w", err)
		}
		if err := os.Mkdir(dst, 0755 /* rwxr-xr-x */); err != nil {
			return fmt.Errorf("copyToStore: mkdir error: %w", err)
		}
		for _, entry := range entries {
			srcF := path.Join(src, entry.Name())
			dstF := path.Join(dst, entry.Name())

			srcFStat, err := os.Lstat(srcF)
			if err != nil {
				return fmt.Errorf("copyToStore: srcFstat error: %w", err)
			}

			if srcFStat.Mode().IsDir() {
				if err := copyToStore(srcF, dstF); err != nil {
					return fmt.Errorf("copyToStore: nested copyToStore (%s -> %s) error: %w", srcF, dstF, err)
				}
			} else {
				if err := copyFile(srcF, dstF, srcFStat); err != nil {
					return fmt.Errorf("copyToStore: nested copyFile (%s -> %s) error: %w", srcF, dstF, err)
				}
			}
		}
		return nil
	} else {
		return copyFile(src, dst, srcStat)
	}
}

func (st *Store) StorePathExists(name string, outputName string, sha256sum []byte) (bool, error) {
	p, err := st.ComputePath(name, outputName, sha256sum)
	if err != nil {
		return false, err
	}
	return st.storePathExists(p), nil
}

func (st *Store) storePathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (st *Store) CopyToStore(source string, name string, outputName string, sha256sum []byte, dependencyFullStorePaths []string) (string, error) {
	p, err := st.ComputePath(name, outputName, sha256sum)
	if err != nil {
		return p, err
	}

	if st.storePathExists(p) {
		return p, fmt.Errorf("attempted to copy to existing store path from: %s to: %s", source, p)
	}

	hasher, err := Hash(source)
	if err != nil {
		return p, err
	}
	if err := st.MetaSave(p, hasher.Sum(nil), dependencyFullStorePaths); err != nil {
		return p, err
	}

	err = copyToStore(source, p)
	if err != nil {
		return p, err
	}

	return p, nil
}

func (st *Store) GetPath(name string, outputName string, sha256sum []byte) (string, error) {
	p, err := st.ComputePath(name, outputName, sha256sum)
	if err != nil {
		return p, err
	}
	_, err = os.Stat(p)
	if err != nil {
		return p, err
	}
	return p, nil
}

func (st *Store) ComputePath(name string, outputName string, sha256sum []byte) (string, error) {
	name, err := st.computeName(name, outputName, sha256sum)
	if err != nil {
		return name, err
	}
	return path.Join(st.basePath, "store", name), nil
}

func (st *Store) computeName(name string, outputName string, sha256sum []byte) (string, error) {
	if len(sha256sum) != 32 {
		return "", errors.New("sha256sum is not 32 bytes")
	}
	suffix := ""
	if outputName != "out" {
		suffix = "-" + outputName
	}
	return st.filenameHash(sha256sum) + "-" + name + suffix, nil
}

func (st *Store) filenameHash(sha256sum []byte) string {
	// same alphabet as nix https://nix.dev/manual/nix/2.35/protocols/nix32.html
	return base32.NewEncoding("0123456789abcdfghijklmnpqrsvwxyz").WithPadding(base32.NoPadding).EncodeToString(sha256sum)
}

// empty string returned means it doesn't exist in the store and could not be fetched from any binary cache.
// if it exists the full store path will be returned
// for some most derivation types a recipe MUST be specified (otherwise they cannot be hashed).
// The recipe may be nil, in which case those derivation types will always "not exist" in the store
func (st *Store) GetDrvOutput(drv *derivation.Derivation, rec *recipe.Recipe, outputName string) (string, error) {
	var drvHash []byte = nil
	
	if drv.OutputMode() == derivation.OutputFixed {
		drvHash = drv.FixedHashSha256()
	} else if rec != nil {
		var err error = nil
		drvHash, err = rec.Hash()
		if err != nil {
			return "", err
		}

		switch drv.OutputMode() {
		case derivation.OutputContentAddressed:
			hash, err := st.CAMapLookup(drv.Name(), outputName, drvHash)
			if err != nil {
				return "", err
			}
			drvHash = hash
		}
	}

	if len(drvHash) == 0 {
		return "", nil
	}

	path, err := st.GetPath(drv.Name(), outputName, drvHash)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return path, nil
}

// returns a placeholder path that has the same length as a real store path would have later for easy replacing
func (st *Store) PlaceholderOutputPath(
	prefix string,
	packageName string,
	outputName string,
) (string, error) {
	hasher := sha256.New()
    var output string
    if _, err := io.WriteString(hasher, "PlaceholderOutputPath:"); err != nil {
        return output, err
    }
	if _, err := io.WriteString(hasher, packageName); err != nil {
        return output, err
    }
    if _, err := io.WriteString(hasher, outputName); err != nil {
        return output, err
    }
    hash := hasher.Sum(nil)

	var realPathLen int
	if p, err := st.ComputePath(packageName, outputName, hash); err != nil {
		return "", err
	} else {
		realPathLen = len(p)
	}

	hashStr := st.filenameHash(hash)

	// we want at least 10 chars of our hash in the output...
	if len(prefix) + 10 >= realPathLen {
		return "", errors.New("PlaceholderOutputPath: prefix too long")
	}

	out := prefix
	for len(out) < realPathLen {
		missing := realPathLen - len(out)
		if missing > len(hashStr) {
			missing = len(hashStr)
		}
		out += hashStr[:missing]
	}

	return out, nil
}

func (st *Store) TraverseReferences(fullStorePaths []string, includeInputs bool, recurse bool) ([]string, error) {
	foundStorePaths := []string{}
	seen := make(map[string]struct{})
	toVisit := []string{}

	for _, p := range fullStorePaths {
		seen[p] = struct{}{}
		toVisit = append(toVisit, p)
		if includeInputs {
			foundStorePaths = append(foundStorePaths, p)
		}
	}

	for len(toVisit) != 0 {
		visiting := toVisit[0]
		toVisit = toVisit[1:]

		_, refs, err := st.MetaLookup(visiting)
		if err != nil {
			return nil, err
		}

		for _, r := range refs {
			// skip seen
			if _, ok := seen[r]; ok {
				continue
			}

			seen[r] = struct{}{}
			foundStorePaths = append(foundStorePaths, r)

			if recurse {
				toVisit = append(toVisit, r)
			}
		}
	}

	return foundStorePaths, nil
}
