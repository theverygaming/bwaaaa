// Builder-Agnostic hashable build recipe
package recipe;

import "bwaaaa/bwaaaa/derivation"
import "crypto/sha256"
import "encoding/binary"
import "fmt"
import "sort"
import "io"

type StringMapEntry struct {
    Key string
    Value string
}

type Recipe struct {
    // *ALL* store references here are either full real store paths or references to
    // the (nonexistant) outputs of this soon-to-be derivation, generated with the
    // function derivation.SelfOutputPlaceholderHash (to be replaced before build)

    // All lists contained here are SORTED and for convenience there are NO MAPS, instead
    // all usually map-like structures (e.g. env) are represented by lists as that means
    // there shall never be issues with sorting.

    name string // derivation name
    outputs []StringMapEntry // map from output name (key) to output placeholder hashes (value) (derivation.SelfOutputPlaceholderHash). MUST be replaced in the instructions prior to running the build.
    outputMode derivation.DerivationOutputMode
    fixedHashSha256 []byte // for outputMode=OutputFixed specifically
    dependencyStorePaths []string // store paths of all dependencies
    buildPlatform string
    builderPath string // full path to builder executable (contains a store path and a suffix)
    args []string // arguments to builder
    env []StringMapEntry // build environment
    buildFiles []StringMapEntry // content will be copied into build env as files and pointed to by env vars BUILD_FILE_<caps_name>
    hashCachedSha256 []byte // cached hash
};

func (rec *Recipe) Name() string {
    return rec.name
}

func (rec *Recipe) Outputs() []StringMapEntry {
    out := make([]StringMapEntry, len(rec.outputs))
    copy(out, rec.outputs)
    return out
}

func (rec *Recipe) OutputMode() derivation.DerivationOutputMode {
    return rec.outputMode
}

func (rec *Recipe) FixedHashSha256() []byte {
    out := make([]byte, len(rec.fixedHashSha256))
    copy(out, rec.fixedHashSha256)
    return out
}

func (rec *Recipe) DependencyStorePaths() []string {
    out := make([]string, len(rec.dependencyStorePaths))
    copy(out, rec.dependencyStorePaths)
    return out
}

func (rec *Recipe) BuildPlatform() string {
    return rec.buildPlatform
}

func (rec *Recipe) BuilderPath() string {
    return rec.builderPath
}

func (rec *Recipe) Args() []string {
    out := make([]string, len(rec.args))
    copy(out, rec.args)
    return out
}

func (rec *Recipe) Env() []StringMapEntry {
    out := make([]StringMapEntry, len(rec.env))
    copy(out, rec.env)
    return out
}

func (rec *Recipe) BuildFiles() []StringMapEntry {
    out := make([]StringMapEntry, len(rec.buildFiles))
    copy(out, rec.buildFiles)
    return out
}

func FromDerivation(
    drv *derivation.Derivation,
    inputPaths []string, // resolved input store paths
    stringReplace func(s string) (string, error), // for replacing placeholders with store paths in args, env etc.
) (*Recipe, error) {
    if drv.BuildInfo() == nil {
		return nil, fmt.Errorf("tried converting derivation without any BuildInfo to recipe (name: %s)", drv.Name())
	}

    // outputs
    outputs := []StringMapEntry{}
    outputsDupe := make(map[string]struct{})
    for _, o := range drv.Outputs() {
        if _, exists := outputsDupe[o]; exists {
            continue // duplicates get ignored
        }
        outputsDupe[o] = struct{}{}

        hash, err := derivation.SelfOutputPlaceholderHash(o)
        if err != nil {
            return nil, err
        }
        outputs = append(outputs, StringMapEntry{
            Key: o,
            Value: hash,
        })
    }
    sort.Slice(outputs, func(i int, j int) bool {
        return outputs[i].Key < outputs[j].Key
    })

    // dependencyStorePaths
    if len(drv.BuildInfo().Inputs()) != len(inputPaths) {
        return nil, fmt.Errorf("inputPaths length does not match with derivation inputs length")
    }
    dependencyStorePaths := []string{}
    dependencyStorePathsDupe := make(map[string]struct{})
    for _, p := range inputPaths {
        if _, exists := dependencyStorePathsDupe[p]; exists {
            continue // duplicates get ignored
        }
        dependencyStorePathsDupe[p] = struct{}{}

        dependencyStorePaths = append(dependencyStorePaths, p)
    }
    sort.Slice(dependencyStorePaths, func(i int, j int) bool {
        return dependencyStorePaths[i] < dependencyStorePaths[j]
    })

    // builderPath
    builderPath, err := stringReplace(drv.BuildInfo().Builder())
    if err != nil {
        return nil, err
    }

    // args
    args := make([]string, len(drv.BuildInfo().Args()))
    for i, a := range drv.BuildInfo().Args() {
        fixed, err := stringReplace(a)
        if err != nil {
            return nil, err
        }
        args[i] = fixed
    }

    // env
    env := []StringMapEntry{}
    envKeysDupe := make(map[string]struct{})
    for k, v := range drv.BuildInfo().Env() {
        fixedK, err := stringReplace(k)
        if err != nil {
            return nil, err
        }
        if _, exists := envKeysDupe[fixedK]; exists {
            return nil, fmt.Errorf("duplicate env key after stringReplace before: %s after: %s", k, fixedK)
        }
        envKeysDupe[fixedK] = struct{}{}

        fixedV, err := stringReplace(v)
        if err != nil {
            return nil, err
        }
        env = append(env, StringMapEntry{
            Key: fixedK,
            Value: fixedV,
        })
    }
    sort.Slice(env, func(i int, j int) bool {
        return env[i].Key < env[j].Key
    })

    // buildFiles
    buildFiles := []StringMapEntry{}
    for k, v := range drv.BuildInfo().BuildFiles() {
        fixedV, err := stringReplace(v)
        if err != nil {
            return nil, err
        }
        buildFiles = append(buildFiles, StringMapEntry{
            Key: k,
            Value: fixedV,
        })
    }
    sort.Slice(buildFiles, func(i int, j int) bool {
        return buildFiles[i].Key < buildFiles[j].Key
    })

    return &Recipe{
        name: drv.Name(),
        outputs: outputs,
        outputMode: drv.OutputMode(),
        fixedHashSha256: drv.FixedHashSha256(),
        dependencyStorePaths: dependencyStorePaths,
        buildPlatform: drv.BuildInfo().BuildPlatform(),
        builderPath: builderPath,
        args: args,
        env: env,
        buildFiles: buildFiles,
        hashCachedSha256: nil,
    }, nil
}

func (rec *Recipe) Hash() ([]byte, error) {
    if len(rec.hashCachedSha256) == 32 {
        return rec.hashCachedSha256, nil
    }
    hasher := sha256.New()

    if _, err := io.WriteString(hasher, "Recipe:"); err != nil {
        return nil, err
    }
    // name
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.name))); err != nil {
        return nil, err
    }
    if _, err := io.WriteString(hasher, rec.name); err != nil {
        return nil, err
    }
    // outputs
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.outputs))); err != nil {
        return nil, err
    }
    for _, i := range rec.outputs {
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Key))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Key); err != nil {
            return nil, err
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Value))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Value); err != nil {
            return nil, err
        }
    }
    // outputMode
    if err := binary.Write(hasher, binary.LittleEndian, uint64(rec.outputMode)); err != nil {
        return nil, err
    }
    // fixedHashSha256
    if rec.outputMode == derivation.OutputFixed {
        if _, err := hasher.Write(rec.fixedHashSha256); err != nil {
            return nil, err
        }
    }
    // dependencyStorePaths
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.dependencyStorePaths))); err != nil {
        return nil, err
    }
    for _, i := range rec.dependencyStorePaths {
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i); err != nil {
            return nil, err
        }
    }
    // buildPlatform
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.buildPlatform))); err != nil {
        return nil, err
    }
    if _, err := io.WriteString(hasher, rec.buildPlatform); err != nil {
        return nil, err
    }
    // builderPath
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.builderPath))); err != nil {
        return nil, err
    }
    if _, err := io.WriteString(hasher, rec.builderPath); err != nil {
        return nil, err
    }
    // args
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.args))); err != nil {
        return nil, err
    }
    for _, i := range rec.args {
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i); err != nil {
            return nil, err
        }
    }
    // env
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.env))); err != nil {
        return nil, err
    }
    for _, i := range rec.env {
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Key))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Key); err != nil {
            return nil, err
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Value))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Value); err != nil {
            return nil, err
        }
    }
    // buildFiles
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(rec.buildFiles))); err != nil {
        return nil, err
    }
    for _, i := range rec.buildFiles {
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Key))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Key); err != nil {
            return nil, err
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(i.Value))); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, i.Value); err != nil {
            return nil, err
        }
    }

    hash := hasher.Sum(nil)
    rec.hashCachedSha256 = hash
    return hash, nil
}
