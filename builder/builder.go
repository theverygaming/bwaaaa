package builder;

import "bwaaaa/bwaaaa/derivation"
import "bwaaaa/bwaaaa/store"
import "fmt"
import "strings"
import "encoding/json"
import "os"
import "os/exec"
import "path"
import "io"
import "path/filepath"
import "io/fs"
import "bytes"
import "encoding/base64"
import "os/user"
import "strconv"
import "bwaaaa/bwaaaa/recipe"
import "runtime"

type Builder interface {
	Build(drv *derivation.Derivation) (string, error)
}

type OciBuilder struct {
	store *store.Store
}

func NewOciBuilder(store *store.Store) (*OciBuilder, error) {
	return &OciBuilder{
		store: store,
	}, nil
}

func (builder *OciBuilder) Build(drv *derivation.Derivation) (string, error) {
	paths, err := builder.build(drv, []string{"out"})
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

func postBuildPrep(targetPath string, replace map[string]string, detectStrings map[string]bool) error {
	return filepath.WalkDir(targetPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type() & fs.ModeSymlink != 0 {
			linkDest, err := os.Readlink(path)
			if err != nil {
				return err
			}
			for s, seen := range detectStrings {
				if seen {
					continue
				}
				if strings.Contains(linkDest, s) {
					detectStrings[s] = true
				}
			}
			for sold, snew := range replace {
				if len(sold) != len(snew) {
					return fmt.Errorf("postBuildPrep replace string length mismatch. Only strings with equal lengths can be replaced.")
				}
				linkDest = strings.ReplaceAll(linkDest, sold, snew)
			}
			err = os.Remove(path)
			if err != nil {
				return err
			}
			err = os.Symlink(linkDest, path)
			if err != nil {
				return err
			}
			return nil
		}

		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer f.Close()

		content, err := io.ReadAll(f)
		if err != nil {
			return err
		}

		for s, seen := range detectStrings {
			if seen {
				continue
			}
			b := []byte(s)
			if bytes.Contains(content, b) {
				detectStrings[s] = true
			}
		}

		for sold, snew := range replace {
			old := []byte(sold)
			new := []byte(snew)
			if len(old) != len(new) {
				return fmt.Errorf("postBuildPrep replace string length mismatch. Only strings with equal lengths can be replaced.")
			}
			content = bytes.ReplaceAll(content, old, new)
		}

		_, err = f.WriteAt(content, 0)
		if err != nil {
			return err
		}

		return nil
	})
}

// returns out paths in order of outputs
func (builder *OciBuilder) build(
	drv *derivation.Derivation,
	outputNames []string, // multiple outputs specified here, as (currently not implemented but whatever) one might have to fetch things from a binary cache
) ([]string, error) {
	// check if maybe all the outputs we need exist already
	foundAll, foundOutPaths, err := builder.checkAllOutputsExist(drv, nil, outputNames)
	if err != nil {
		return nil, err
	}
	if foundAll {
		return foundOutPaths, nil
	}

	if drv.BuildInfo() == nil {
		return nil, fmt.Errorf("tried building derivation without any BuildInfo (name: %s)", drv.Name())
	}

	// build/get all build dependencies
	inputsOutPaths, err := builder.buildDependencyMap(drv.BuildInfo().Inputs())
	if err != nil {
		return nil, err
	}

	mapReplace := func (replacements map[string]string, str string) string {
		for key, value := range replacements {
			str = strings.ReplaceAll(str, key, value)
		}
		return str
	}

	// build recipe
	// NOTE: we only do replacing of OutputPlaceholderHash on DIRECT inputs, not inputs resulting from references of these inputs
	// this is to force the user to *always* properly include dependencies directly instead of accidentally forgetting something
	// and it going unnoticed, as it's a reference of a dependency *somewhere* down the tree
	directInputPaths := []string{}
	for _, v := range inputsOutPaths {
		directInputPaths = append(directInputPaths, v)
	}
	// include all references these direct dependencies have
	inputPaths, err := builder.store.TraverseReferences(directInputPaths, true, true)
	if err != nil {
		return nil, err
	}

	rec, err := recipe.FromDerivation(drv, inputPaths, func(s string) (string, error) {
		return mapReplace(inputsOutPaths, s), nil
	})
	if err != nil {
		return nil, err
	}

	// check if maybe all the outputs we need exist already
	foundAll, foundOutPaths, err = builder.checkAllOutputsExist(drv, rec, outputNames)
	if err != nil {
		return nil, err
	}
	if foundAll {
		return foundOutPaths, nil
	}

	if !(rec.BuildPlatform() == "x86-linux" || rec.BuildPlatform() == "x86_64-linux") {
		return nil, fmt.Errorf("unsupported buildPlatform (%s)", rec.BuildPlatform())
	}

	// create temporary build directory
	tmpd, err := os.MkdirTemp("", "builder")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpd)
	if err := os.Mkdir(path.Join(tmpd, "rootfs"), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(path.Join(tmpd, "buildout"), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(path.Join(tmpd, "buildfiles"), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(path.Join(tmpd, "workdir"), 0700); err != nil {
		return nil, err
	}

	selfOutputs := make(map[string]string) // output placeholder hash -> full placeholder path (inside builder)
	selfOutputsPlaceholders := make(map[string]string) // output name -> full placeholder path (inside builder)
	selfOutputDirs := make(map[string]string) // output name -> full path to actual build output directory (outside builder)
	for _, name := range drv.Outputs() {
		hash, err := derivation.SelfOutputPlaceholderHash(name)
		if err != nil {
			return nil, err
		}
		placeholder, err := builder.store.PlaceholderOutputPath("/out/", drv.Name(), name)
		if err != nil {
			return nil, err
		}
		selfOutputs[hash] = placeholder
		selfOutputsPlaceholders[name] = placeholder
		selfOutputDirs[name] = strings.Replace(placeholder, "/out/", path.Join(tmpd, "buildout") + "/", 1)
	}

	builderA := mapReplace(selfOutputs, rec.BuilderPath())
	args := []string{}
	for _, a := range rec.Args() {
		args = append(args, mapReplace(selfOutputs, a))
	}
	buildEnv := []string{}
	for _, e := range rec.Env() {
		buildEnv = append(buildEnv, e.Key + "=" + mapReplace(selfOutputs, e.Value))
	}
	for _, bf := range rec.BuildFiles() {
		p := path.Join("/buildfiles", bf.Key)
		f, err := os.OpenFile(path.Join(tmpd, p), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0770)
		if err != nil {
			return nil, err
		}
		_, err = io.WriteString(f, mapReplace(selfOutputs, bf.Value))
		if err != nil {
			f.Close()
			return nil, err
		}
		f.Close()
		buildEnv = append(buildEnv, "BUILD_FILE_" + strings.ToUpper(bf.Key) + "=" + p)
	}

	// build job count
	buildEnv = append(buildEnv, "BWAAAA_BUILD_JOBS=" + strconv.Itoa(runtime.NumCPU()))

	containerMounts := []any{
		map[string]any{
			"destination": "/proc",
			"source": "proc",
			"type": "proc",
		},
		map[string]any{
			"destination": "/out",
			"source": path.Join(tmpd, "buildout"),
			"options": []any{
				"rbind",
				"rw",
			},
		},
		map[string]any{
			"destination": "/buildfiles",
			"source": path.Join(tmpd, "buildfiles"),
			"options": []any{
				"rbind",
				"ro",
			},
		},
		map[string]any{
			"destination": "/workdir",
			"source": path.Join(tmpd, "workdir"),
			"options": []any{
				"rbind",
				"rw",
			},
		},
	}
	for _, p := range inputPaths {
		containerMounts = append(containerMounts, map[string]any{
			"destination": p,
			"source": p,
			"options": []any{
				"rbind",
				"ro",
			},
		})
	}

	containerNamespaces := []any{
		map[string]any{
			"type": "pid",
		},
		map[string]any{
			"type": "mount",
		},
		map[string]any{
			"type": "ipc",
		},
		map[string]any{
			"type": "uts",
		},
		map[string]any{
			"type": "user",
		},
		map[string]any{
			"type": "cgroup",
		},
		map[string]any{
			"type": "time",
		},
	}

	// only fixed-output derivations get network access
	// (network access means we do not have a network namespace which means we share one with the host!)
	if drv.OutputMode() == derivation.OutputFixed {
		// fix DNS :3
		if err := os.Mkdir(path.Join(tmpd, "rootfs", "etc"), 0700); err != nil {
			return nil, err
		}
		f, err := os.Create(path.Join(tmpd, "rootfs", "etc", "resolv.conf"))
		if err != nil {
			return nil, err
		}
		_, err = io.WriteString(f, "nameserver 9.9.9.9\nnameserver 1.1.1.1\nnameserver 8.8.8.8\nnameserver 8.8.4.4\n")
		if err != nil {
			f.Close()
			return nil, err
		}
		f.Close()
	} else {
		containerNamespaces = append(containerNamespaces, map[string]any{
			"type": "network",
		})
	}

	currentUser, err := user.Current()
	if err != nil {
		return nil, err
	}
	currentUid, err := strconv.ParseInt(currentUser.Uid, 10, 64)
	if err != nil {
		return nil, err
	}
	currentGid, err := strconv.ParseInt(currentUser.Gid, 10, 64)
	if err != nil {
		return nil, err
	}

	containerSpec := map[string]any{
		"ociVersion": "0.1.0",
		"process": map[string]any{
			"terminal": false,
			"cwd": "/workdir",
			"env": buildEnv, // format like environ. ["A=hello", "B=world"]
			"args": append([]string{builderA}, args...),
		},
		"root": map[string]any{
			"path": path.Join(tmpd, "rootfs"),
			"readonly": false,
		},
		"mounts": containerMounts,
		"linux": map[string]any{
			"uidMappings": []any{
				map[string]any{
					"containerID": 0,
					"hostID": currentUid,
					"size": 1,
				},
			},
			"gidMappings": []any{
				map[string]any{
					"containerID": 0,
					"hostID": currentGid,
					"size": 1,
				},
			},
			"namespaces": containerNamespaces,
		},
	}
	jsonBytes, err := json.Marshal(containerSpec)
	if err != nil {
		return nil, err
	}

	if err := os.WriteFile(path.Join(tmpd, "config.json"), jsonBytes, 0600); err != nil {
		return nil, err
	}

	fmt.Println("builder debug: building", drv.Name())
	for _, p := range inputPaths {
		fmt.Println("builder debug: using input:", p)
	}
	defer func () {
		exec.Command("runc", "delete", "-f", "builder").Run()
	}()
	cmd := exec.Command("runc", "run", "-b", tmpd, "builder")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	outReplace := make(map[string]string)
	outHashes := make(map[string][]byte)
	for _, outname := range drv.Outputs() {
		switch drv.OutputMode() {
		case derivation.OutputContentAddressed:
			hasher, err := store.Hash(selfOutputDirs[outname])
			if err != nil {
				return nil, err
			}
			hashBytes := hasher.Sum(nil)
			outHashes[outname] = hashBytes
			storePath, err := builder.store.ComputePath(drv.Name(), outname, hashBytes)
			if err != nil {
				return nil, err
			}
			outReplace[selfOutputsPlaceholders[outname]] = storePath
			recipeHash, err := rec.Hash()
			if err != nil {
				return nil, err
			}
			// map the input hash to the content hash
			if err := builder.store.CAMapSave(drv.Name(), outname, recipeHash, hashBytes); err != nil {
				return nil, err
			}
		case derivation.OutputFixed:
			hasher, err := store.Hash(selfOutputDirs[outname])
			if err != nil {
				return nil, err
			}
			hashBytes := hasher.Sum(nil)
			if !bytes.Equal(hashBytes, drv.FixedHashSha256()) {
				sExpected := "sha256-" + base64.StdEncoding.EncodeToString(drv.FixedHashSha256())
				sGot := "sha256-" + base64.StdEncoding.EncodeToString(hashBytes)
				return nil, fmt.Errorf("builder expected hash %s got: %s", sExpected, sGot)
			}
			outHashes[outname] = drv.FixedHashSha256()
			storePath, err := builder.store.ComputePath(drv.Name(), outname, drv.FixedHashSha256())
			if err != nil {
				return nil, err
			}
			outReplace[selfOutputsPlaceholders[outname]] = storePath
		case derivation.OutputInputAddressed:
			recipeHash, err := rec.Hash()
			if err != nil {
				return nil, err
			}
			outHashes[outname] = recipeHash
			storePath, err := builder.store.ComputePath(drv.Name(), outname, recipeHash)
			if err != nil {
				return nil, err
			}
			outReplace[selfOutputsPlaceholders[outname]] = storePath
		}
	}

	outStorePaths := make(map[string]string)

	for _, outname := range drv.Outputs() {
		// in the CA case a store path may exist already since we may have just built the exact same thing. In that case avoid doing the store copy.
		if drv.OutputMode() == derivation.OutputContentAddressed {
			exists, err := builder.store.StorePathExists(drv.Name(), outname, outHashes[outname])
			if err != nil {
				return nil, err
			}
			if exists {
				storePath, err := builder.store.ComputePath(drv.Name(), outname, outHashes[outname])
				if err != nil {
					return nil, err
				}
				outStorePaths[outname] = storePath
				continue
			}
		}

		// do output prep and dependency detection
		detectStrings := make(map[string]bool)
		for _, v := range inputPaths {
			detectStrings[v] = false
		}
		if err := postBuildPrep(selfOutputDirs[outname], outReplace, detectStrings); err != nil {
			return nil, err
		}
		dependencyFullStorePaths := []string{}
		for k, v := range detectStrings {
			if v {
				fmt.Println("builder debug: detected dependency: ", k)
				dependencyFullStorePaths = append(dependencyFullStorePaths, k)
			}
		}

		storePath, err := builder.store.CopyToStore(selfOutputDirs[outname], drv.Name(), outname, outHashes[outname], dependencyFullStorePaths)
		if err != nil {
			return nil, err
		}
		outStorePaths[outname] = storePath
	}

	ret := []string{}
	for _, outname := range outputNames {
		path, ok := outStorePaths[outname]
		if !ok {
			return nil, fmt.Errorf("derivation did not produce output '%s' that was asked for", outname)
		}
		ret = append(ret, path)
	}
	return ret, nil
}

// returns map of OutputPlaceholderHash to store path
func (builder *OciBuilder) buildDependencyMap(deps []*derivation.DerivationDependency) (map[string]string, error) {
	outPaths := make(map[string]string)
	for _, depinfo := range deps {
		ph, err := depinfo.Derivation().OutputPlaceholderHash(depinfo.OutputName())
		if err != nil {
			return nil, err
		}
		paths, err := builder.build(depinfo.Derivation(), []string{depinfo.OutputName()})
		if err != nil {
			return nil, err
		}
		outPaths[ph] = paths[0]
	}
	return outPaths, nil
}

// checks if all listed outputs for the given derivation exist.
// returns if they all exist (bool), the paths found, (in order of outputNames specified) ([]string), and an error.
func (builder *OciBuilder) checkAllOutputsExist(drv *derivation.Derivation, rec *recipe.Recipe, outputNames []string) (bool, []string, error) {
	foundOutPaths := []string{}
	foundAll := true
	for _, outputName := range outputNames {
		path, err := builder.store.GetDrvOutput(drv, rec, outputName)
		if err != nil {
			return false, nil, err
		}
		if path == "" {
			foundAll = false
			break
		}
		foundOutPaths = append(foundOutPaths, path)
	}
	return foundAll, foundOutPaths, nil
}
