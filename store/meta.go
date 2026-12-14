package store

import "os"
import "fmt"
import "encoding/json"
import "encoding/base64"
import "strings"
import "path"

// store path metadata lookup

// mom can we have a database?
// we have a database at home
// database at home:

func (st *Store) getMetaPath(fullPath string) (string, error) {
	p := fullPath + ".meta"
	return p, nil
}

type storeMeta struct {
	FinalSha256sum *string `json:"finalSha256sum"`
	References *[]string `json:"references"`
}

func (st *Store) MetaLookup(fullPath string) (
	[]byte, // expected store hash of the final output (post-patch, ready to execute) for integrity verification
	[]string, // list of store paths this derivation references (full store paths)
	error,
) {
	// get path
	p, err := st.getMetaPath(fullPath)
	if err != nil {
		return nil, nil, fmt.Errorf("MetaLookup: error getting path (while processing path %s) %w", fullPath, err)
	}

	content, err := os.ReadFile(p)
    if err != nil {
        return nil, nil, fmt.Errorf("MetaLookup: error reading file (while processing path %s) %w", p, err)
    }

	var meta storeMeta
	if err := json.Unmarshal(content, &meta); err != nil {
		return nil, nil, fmt.Errorf("MetaLookup: JSON error (while processing path %s) %w", p, err)
	}

	// finalSha256sum
	if meta.FinalSha256sum == nil {
        return nil, nil, fmt.Errorf("MetaLookup: expected key finalSha256sum (while processing path %s)", p)
    }
	finalSha256sum, err := base64.StdEncoding.DecodeString(*meta.FinalSha256sum)
	if err != nil {
		return nil, nil, err
	}
	if len(finalSha256sum) != 32 {
		return nil, nil, fmt.Errorf("MetaLookup: expected finalSha256sum to be exactly 32 bytes, got %d bytes (while processing path %s)", len(finalSha256sum), p)
	}

	// references
	if meta.References == nil {
        return nil, nil, fmt.Errorf("MetaLookup: expected key references  (while processing path %s)", p)
    }
	fullReferences := []string{}
	for _, r := range *meta.References {
		fullReferences = append(fullReferences, path.Join(st.basePath, "store", r))
	}

	return finalSha256sum, fullReferences, nil
}

func (st *Store) MetaSave(
	fullPath string, // full store path to save to
	finalSha256sum []byte, // expected store hash of the final output (post-patch, ready to execute) for integrity verification
	references []string, // list of store paths this derivation references (full store paths)
) error {
	// make sure the hash is sane
	if len(finalSha256sum) != 32 {
		return fmt.Errorf("MetaSave: expected finalSha256sum to be exactly 32 bytes, got %d bytes", len(finalSha256sum))
	}

	// grab the destination path
	p, err := st.getMetaPath(fullPath)
	if err != nil {
		return err
	}

	strippedReferences := []string{}
	for _, r := range references {
		prefix := path.Join(st.basePath, "store") + "/"
		if !strings.HasPrefix(r, prefix) {
			return fmt.Errorf("MetaSave: missing prefix %s from references string %s", prefix, r)
		}
		rnew := strings.TrimPrefix(r, prefix)
		strippedReferences = append(strippedReferences, rnew)
	}

	meta := map[string]any{
		"finalSha256sum": base64.StdEncoding.EncodeToString(finalSha256sum),
		"references": strippedReferences,
	}
	jsonBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}

	// Write the metadata
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(jsonBytes)
	if err != nil {
		return err
	}

	return nil
}
