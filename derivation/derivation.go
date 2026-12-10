package derivation;

import "io"
import "crypto/sha256"
import "encoding/binary"
import "encoding/hex"
import "sort"
import "bytes"
import "errors"

type DerivationOutputMode int

const (
    OutputInputAddressed DerivationOutputMode = iota
    OutputContentAddressed
    OutputFixed // NOTE: fixed output derivations can only have a single output
)

type Derivation struct {
    name string
    outputs []string
    outputMode DerivationOutputMode
    fixedHashSha256 []byte // for outputMode=OutputFixed specifically
    buildInfo *DerivationBuildInfo // optional. Sometimes derivations may have no build information attached to them.
    hashCachedSha256 []byte // cached hash
}

type DerivationDependency struct {
	derivation *Derivation
	outputName string
	hashCachedSha256 []byte // cached hash
}

func (drv *Derivation) Name() string {
	return drv.name
}

func (drv *Derivation) Outputs() []string {
	return drv.outputs
}

func (drv *Derivation) OutputMode() DerivationOutputMode {
	return drv.outputMode
}

func (drv *Derivation) BuildInfo() *DerivationBuildInfo {
	return drv.buildInfo
}

func (drv *Derivation) FixedHashSha256() []byte {
	return drv.fixedHashSha256
}

func (drvDep *DerivationDependency) Derivation() *Derivation {
	return drvDep.derivation
}

func (drvDep *DerivationDependency) OutputName() string {
	return drvDep.outputName
}

func NewDependency(drv *Derivation, outputName string) *DerivationDependency {
	// FIXME: verify the outputName exists
	return &DerivationDependency{
		derivation: drv,
		outputName: outputName,
		hashCachedSha256: nil,
	}
}

func New(
	name string,
	outputs []string,
	outputMode DerivationOutputMode,
	fixedHashSha256 []byte, // nil for non-fixed derivation
) (*Derivation, error) {
	if outputMode != OutputFixed && fixedHashSha256 != nil {
		return nil, errors.New("a non-fixed output derivation may not have a fixed hash")
	} else if outputMode == OutputFixed && len(fixedHashSha256) != 32 {
		return nil, errors.New("fixed output derivation: missing or invalid hash")
	}
	drv := &Derivation{
		name: name,
		outputs: outputs,
		outputMode: outputMode,
		fixedHashSha256: fixedHashSha256,
		buildInfo: nil,
		hashCachedSha256: nil,
	}
	return drv, nil
}

type DerivationBuildInfo struct {
    buildPlatform string // platform the build is executed on
    builder string // builder executable path
    args []string // builder args
    inputs []*DerivationDependency // build-time inputs, runtime dependencies will be determined after build
    env map[string]string
    buildFiles map[string]string // content will be copied into build env as files and pointed to by env vars BUILD_FILE_<caps_name>
}

func (drvBuild *DerivationBuildInfo) BuildPlatform() string {
	return drvBuild.buildPlatform
}

func (drvBuild *DerivationBuildInfo) Builder() string {
	return drvBuild.builder
}

func (drvBuild *DerivationBuildInfo) Args() []string {
	return drvBuild.args
}

func (drvBuild *DerivationBuildInfo) Inputs() []*DerivationDependency {
	return drvBuild.inputs
}

func (drvBuild *DerivationBuildInfo) Env() map[string]string {
	return drvBuild.env
}

func (drvBuild *DerivationBuildInfo) BuildFiles() map[string]string {
	return drvBuild.buildFiles
}

func (drv *Derivation) SetBuildInfo(
	platform string, // platform the build is executed on
	builder string, // builder executable path
	args []string, // builder args
	inputs []*DerivationDependency,
	env map[string]string,
	buildFiles map[string]string, // content will be copied into build env as files and pointed to by env vars F_<caps_name>
) error {
	if drv.hashCachedSha256 != nil {
		return errors.New("SetBuildInfo called but derivation already has a cached hash")
	}
	if drv.buildInfo != nil {
		return errors.New("SetBuildInfo called but derivation already has buildInfo")
	}
    inputsDeduped := []*DerivationDependency{}
    inputsDedupedMap := make(map[[32]byte]struct{})
    for _, inp := range inputs {
        hash, err := inp.EarlyHash()
        if err != nil {
            return err
        }
        var key [32]byte
        copy(key[:], hash)
        _, exists := inputsDedupedMap[key]
        if exists {
            continue
        }
        inputsDedupedMap[key] = struct{}{}

        inputsDeduped = append(inputsDeduped, inp)
    }
	// FIXME: ensure that fixed output derivations can only have a single output
	drv.buildInfo = &DerivationBuildInfo{
		buildPlatform: platform,
		builder: builder,
		args: args,
		inputs: inputsDeduped,
		env: env,
		buildFiles: buildFiles,
	}
	return nil
}

func (drv *Derivation) EarlyHash() ([]byte, error) {
    if len(drv.hashCachedSha256) == 32 {
        return drv.hashCachedSha256, nil
    }
    hasher := sha256.New()
    if _, err := io.WriteString(hasher, "Derivation:"); err != nil {
        return nil, err
    }
    if _, err := io.WriteString(hasher, drv.name); err != nil {
        return nil, err
    }
    if err := binary.Write(hasher, binary.LittleEndian, uint64(len(drv.outputs))); err != nil {
        return nil, err
    }
    for _, i := range drv.outputs {
        if _, err := io.WriteString(hasher, i); err != nil {
            return nil, err
        }
    }
    if err := binary.Write(hasher, binary.LittleEndian, uint64(drv.outputMode)); err != nil {
        return nil, err
    }
    if drv.outputMode == OutputFixed {
        if _, err := hasher.Write(drv.fixedHashSha256); err != nil {
            return nil, err
        }
    }
    if drv.buildInfo != nil {
        if _, err := io.WriteString(hasher, drv.buildInfo.buildPlatform); err != nil {
            return nil, err
        }
        if _, err := io.WriteString(hasher, drv.buildInfo.builder); err != nil {
            return nil, err
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(drv.buildInfo.args))); err != nil {
            return nil, err
        }
        for _, i := range drv.buildInfo.args {
            if _, err := io.WriteString(hasher, i); err != nil {
                return nil, err
            }
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(drv.buildInfo.inputs))); err != nil {
            return nil, err
        }
        inputsHashes := [][]byte{}
        for _, i := range drv.buildInfo.inputs {
            hash, err := i.EarlyHash()
            if err != nil {
                return nil, err
            }
            inputsHashes = append(inputsHashes, hash)
        }
        sort.Slice(inputsHashes, func(i int, j int) bool {
            return bytes.Compare(inputsHashes[i], inputsHashes[j]) < 0
        })
        for _, i := range inputsHashes {
            if _, err := hasher.Write(i); err != nil {
                return nil, err
            }
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(drv.buildInfo.env))); err != nil {
            return nil, err
        }
        for key, value := range drv.buildInfo.env {
            if _, err := io.WriteString(hasher, key); err != nil {
                return nil, err
            }
            if _, err := io.WriteString(hasher, value); err != nil {
                return nil, err
            }
        }
        if err := binary.Write(hasher, binary.LittleEndian, uint64(len(drv.buildInfo.buildFiles))); err != nil {
            return nil, err
        }
        for key, value := range drv.buildInfo.buildFiles {
            if _, err := io.WriteString(hasher, key); err != nil {
                return nil, err
            }
            if _, err := io.WriteString(hasher, value); err != nil {
                return nil, err
            }
        }
    }

    hash := hasher.Sum(nil)
    drv.hashCachedSha256 = hash
    return hash, nil
}


func (dep *DerivationDependency) EarlyHash() ([]byte, error) {
    if len(dep.hashCachedSha256) == 32 {
        return dep.hashCachedSha256, nil
    }

    hasher := sha256.New()
    if _, err := io.WriteString(hasher, "DerivationDependency:"); err != nil {
        return nil, err
    }
    if _, err := io.WriteString(hasher, dep.outputName); err != nil {
        return nil, err
    }
	drvHash, err := dep.derivation.EarlyHash()
	if err != nil {
		return nil, err
	}
	if _, err := hasher.Write(drvHash); err != nil {
		return nil, err
	}

    hash := hasher.Sum(nil)
    dep.hashCachedSha256 = hash
    return hash, nil
}

func (drv *Derivation) OutputPlaceholderHash(outputName string) (string, error) {
    var output string
    hash, err := drv.EarlyHash()
    if err != nil {
        return output, err
    }
    hasher := sha256.New()
    if _, err := io.WriteString(hasher, "DerivationOutput:"); err != nil {
        return output, err
    }
    if _, err := io.WriteString(hasher, outputName); err != nil {
        return output, err
    }
    if _, err := hasher.Write(hash); err != nil {
        return output, err
    }
    outputHash := hasher.Sum(nil)
    output = hex.EncodeToString(outputHash)
    return output, nil
}

func SelfOutputPlaceholderHash(outputName string) (string, error) {
    hasher := sha256.New()
    var output string
    if _, err := io.WriteString(hasher, "SelfDerivationOutput:"); err != nil {
        return output, err
    }
    if _, err := io.WriteString(hasher, outputName); err != nil {
        return output, err
    }
    selfOutputHash := hasher.Sum(nil)
    output = hex.EncodeToString(selfOutputHash)
    return output, nil
}
