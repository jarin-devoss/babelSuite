package suites

import (
	"os"
	"path/filepath"
)

// docsModuleResolver serves what the examples load that is not embedded: the
// plugins (`@plugins/<name>`, registered in platform settings in a real install)
// and the example modules, from the repository.
func docsModuleResolver(name string) (map[string]string, error) {
	root := "../../../examples"
	for _, dir := range []string{"oci-modules", "oci-plugins"} {
		folder := filepath.Join(root, dir, name)
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		files := map[string]string{}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".star" {
				continue
			}
			data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
			if err != nil {
				return nil, err
			}
			files[entry.Name()] = string(data)
		}
		if len(files) > 0 {
			return files, nil
		}
	}
	return nil, nil
}
