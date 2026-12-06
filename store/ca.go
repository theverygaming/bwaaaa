package store

import "os"
import "errors"
import "fmt"

// Content Addressed (CA) store path lookup

// mom can we have a database?
// we have a database at home
// database at home:

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (st *Store) getCAMapPath(name string, outputName string, drvSha256sum []byte) (string, error) {
	p, err := st.ComputePath(name, outputName, drvSha256sum)
	if err != nil {
		return "", err
	}
	p += ".camap"
	return p, nil
}

// Looks up with a given CA derivation output exists, and returns it's content hash. Hash is nil/empty if not found.
func (st *Store) CAMapLookup(name string, outputName string, drvSha256sum []byte) ([]byte, error) {
	// get path
	p, err := st.getCAMapPath(name, outputName, drvSha256sum)
	if err != nil {
		return nil, err
	}

	// check if the path exists, if it doesn't bail out
	exists, err := fileExists(p)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}

	// read the hash from the map file
	hash, err := os.ReadFile(p)
    if err != nil {
        return nil, err
    }
	if len(hash) != 32 {
		return nil, fmt.Errorf("CAMapLookup: expected map file hash to be exactly 32 bytes, got %d bytes", len(hash))
	}
	return hash, nil
}

// Saves that a given CA derivation's output points to a specific content hash
func (st *Store) CAMapSave(name string, outputName string, drvSha256sum []byte, contentSha256sum []byte) error {
	// make sure the input hash is sane
	if len(contentSha256sum) != 32 {
		return fmt.Errorf("CAMapSave: expected contentSha256sum to be exactly 32 bytes, got %d bytes", len(contentSha256sum))
	}

	// grab the destination path
	p, err := st.getCAMapPath(name, outputName, drvSha256sum)
	if err != nil {
		return err
	}

	// check if the destination already exists
	exists, err := fileExists(p)
	if err != nil {
		return err
	}
	if exists {
		return errors.New("CAMapSave: Tried saving to an already existing CA map. The builder is probably broken")
	}

	// Write the content hash to the map file
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(contentSha256sum)
	if err != nil {
		return err
	}

	return nil
}
