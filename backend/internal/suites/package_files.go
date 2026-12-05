package suites

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// What a suite package's files say, read from a map of path to content. The
// directory loader (workspace.go) and the OCI loader in the control plane both
// build a Definition from these, so the two cannot drift apart.

// SurfacesFromFiles builds fully-populated APISurface objects from the OCI
// file map. It reads mock/*.metadata.yaml for MockPath, MockMetadata (adapter,
// fallback, constraints, delay) and api/*.yaml for method/path/summary/host.
// The error names every mock file that could not be read; the surfaces of the
// others are still returned.
// Both loaders of a suite package, the one that reads a directory and the one that
// pulls an OCI layer, call it, so a suite has the same surfaces however it was loaded.
func SurfacesFromFiles(files map[string]string) ([]APISurface, error) {
	type rawOp struct {
		surfaceID string
		detail    contractOperation
		op        APIOperation
	}

	// Step 1 — read mock/*.metadata.yaml. A file that cannot be read is named in
	// the error; the mocks that can be read are still returned.
	mockFiles, problem := MockFiles(files)
	var ops []rawOp
	for _, path := range MockFilePaths(mockFiles) {
		doc := mockFiles[path]
		delay, _ := doc.DelayMillis()
		ops = append(ops, rawOp{
			surfaceID: doc.Service,
			op: APIOperation{
				ID:           doc.Call,
				ContractPath: doc.Contract,
				MockPath:     doc.AnswersPath(path),
				MockMetadata: MockOperationMetadata{
					Adapter:              doc.Speaks,
					DelayMillis:          delay,
					RuntimeURL:           doc.RuntimeURL,
					ParameterConstraints: doc.Constraints(),
					Fallback:             doc.Fallback(),
					State:                doc.MockState(),
					MetadataPath:         path,
				},
			},
		})
	}
	if len(ops) == 0 {
		return nil, problem
	}

	// Step 2 — parse the OpenAPI files under api/: for each, operationId → {method, path, summary, host}.
	byFile := make(map[string]map[string]contractOperation)
	globalHost := ""
	for _, filePath := range sortedPaths(files) {
		content := files[filePath]
		if !strings.HasPrefix(filePath, "api/") {
			continue
		}
		low := strings.ToLower(filePath)
		if !strings.HasSuffix(low, ".yaml") && !strings.HasSuffix(low, ".yml") {
			continue
		}
		var doc struct {
			Servers []struct {
				URL string `yaml:"url"`
			} `yaml:"servers"`
			Paths map[string]map[string]struct {
				OperationID string `yaml:"operationId"`
				Summary     string `yaml:"summary"`
			} `yaml:"paths"`
		}
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			continue
		}
		host := ""
		if len(doc.Servers) > 0 {
			host = strings.TrimSpace(doc.Servers[0].URL)
			if globalHost == "" {
				globalHost = host
			}
		}
		operations := make(map[string]contractOperation)
		for apiPath, methods := range doc.Paths {
			for httpMethod, op := range methods {
				key := strings.TrimSpace(op.OperationID)
				if key == "" {
					continue
				}
				operations[key] = contractOperation{
					method:  strings.ToUpper(httpMethod),
					path:    apiPath,
					summary: strings.TrimSpace(op.Summary),
					host:    host,
				}
			}
		}
		byFile[filePath] = operations
	}

	// Step 3 — a mock is matched to the contract its rules file names, by the exact
	// name of its operation, and to no other. A contract that is not there, or does
	// not define the call, is an error naming both files, not a mock that is matched
	// to some other contract's operation or to none.
	var mismatches []error
	for i := range ops {
		rules := ops[i].op.MockMetadata.MetadataPath
		file, _, _ := strings.Cut(ops[i].op.ContractPath, "#")
		if _, there := files[file]; !there {
			mismatches = append(mismatches, fmt.Errorf("%s: `contract: %s` is not among the suite's files", rules, ops[i].op.ContractPath))
		} else if isHTTPAdapter(ops[i].op.MockMetadata.Adapter) {
			if detail, ok := byFile[file][ops[i].op.ID]; ok {
				ops[i].detail = detail
			} else {
				mismatches = append(mismatches, fmt.Errorf("%s: `call: %s` is not an operationId in %s", rules, ops[i].op.ID, file))
			}
		}
		if detail := ops[i].detail; detail.method != "" {
			ops[i].op.Method = detail.method
			ops[i].op.Name = detail.path
			ops[i].op.Summary = detail.summary
		} else {
			ru := ops[i].op.MockMetadata.RuntimeURL
			if idx := strings.Index(ru, "?"); idx >= 0 {
				ru = ru[:idx]
			}
			parts := strings.SplitN(ru, "/", 6)
			if len(parts) >= 6 {
				ops[i].op.Name = "/" + parts[5]
			}
			ops[i].op.Method = "POST"
		}
	}

	// Step 4 — group by surfaceID preserving first-seen order.
	type surfaceGroup struct {
		ops  []APIOperation
		host string
	}
	groupMap := make(map[string]*surfaceGroup)
	var order []string
	for _, raw := range ops {
		if _, ok := groupMap[raw.surfaceID]; !ok {
			groupMap[raw.surfaceID] = &surfaceGroup{}
			order = append(order, raw.surfaceID)
		}
		grp := groupMap[raw.surfaceID]
		grp.ops = append(grp.ops, raw.op)
		if grp.host == "" && raw.detail.host != "" {
			grp.host = raw.detail.host
		}
	}

	// Step 5 — build surfaces.
	result := make([]APISurface, 0, len(order))
	for _, surfaceID := range order {
		grp := groupMap[surfaceID]
		host := grp.host
		if host == "" {
			host = globalHost
		}
		result = append(result, APISurface{
			ID:         surfaceID,
			Protocol:   surfaceProtocol(grp.ops),
			MockHost:   host,
			Operations: grp.ops,
		})
	}
	return result, errors.Join(append([]error{problem}, mismatches...)...)
}

// contractOperation is what an OpenAPI file says about one operation.
type contractOperation struct {
	method  string
	path    string
	summary string
	host    string
}

// isHTTPAdapter says whether a mock's calls are defined by an OpenAPI operation:
// the REST adapter, or none named, which is the default.
func isHTTPAdapter(adapter string) bool {
	switch strings.ToLower(strings.TrimSpace(adapter)) {
	case "", "rest":
		return true
	}
	return false
}

// surfaceProtocol names the protocol of a surface from the adapters of its
// operations. It was always "REST", so a gRPC or async mock of a pushed suite was
// built into a REST route and never served as what it is.
func surfaceProtocol(operations []APIOperation) string {
	for _, operation := range operations {
		switch strings.ToLower(strings.TrimSpace(operation.MockMetadata.Adapter)) {
		case "grpc":
			return "gRPC"
		case "async":
			return "Async"
		case "websocket":
			return "WebSocket"
		case "graphql":
			return "GraphQL"
		case "soap":
			return "SOAP"
		}
	}
	return "REST"
}
func ProfilesFromFiles(files map[string]string) []ProfileOption {
	type profileDoc struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Default     bool   `yaml:"default"`
		Runtime     struct {
			ProfileFile string `yaml:"profileFile"`
		} `yaml:"runtime"`
	}

	profiles := make([]ProfileOption, 0)
	for path, content := range files {
		if !strings.HasPrefix(path, "profiles/") {
			continue
		}
		if !strings.HasSuffix(path, ".yaml") && !strings.HasSuffix(path, ".yml") {
			continue
		}
		fileName := path[len("profiles/"):]

		var doc profileDoc
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			continue
		}

		label := strings.TrimSpace(doc.Name)
		if label == "" {
			label = humanizeFileName(strings.TrimSuffix(strings.TrimSuffix(fileName, ".yaml"), ".yml"))
		}
		profileFile := strings.TrimSpace(doc.Runtime.ProfileFile)
		if profileFile == "" {
			profileFile = fileName
		}
		profiles = append(profiles, ProfileOption{
			FileName:    profileFile,
			Label:       label,
			Description: strings.TrimSpace(doc.Description),
			Default:     doc.Default,
		})
	}

	sort.Slice(profiles, func(i, j int) bool {
		if profiles[i].Default != profiles[j].Default {
			return profiles[i].Default
		}
		return profiles[i].FileName < profiles[j].FileName
	})
	return profiles
}

func humanizeFileName(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		}
	}
	return strings.Join(parts, " ")
}


func SourceFilesFromMap(files map[string]string) []SourceFile {
	skip := map[string]bool{"metadata.yaml": true}
	result := make([]SourceFile, 0, len(files))
	for path, content := range files {
		if skip[path] {
			continue
		}
		result = append(result, SourceFile{
			Path:     path,
			Language: DetectSourceLanguage(path),
			Content:  content,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func FoldersFromFiles(files map[string]string) []FolderEntry {
	grouped := make(map[string][]string)
	for path := range files {
		if path == "babelsuite-api.json" {
			continue
		}
		slash := strings.Index(path, "/")
		if slash < 0 {
			continue
		}
		dir := path[:slash]
		rel := path[slash+1:]
		if dir == "" || rel == "" {
			continue
		}
		grouped[dir] = append(grouped[dir], rel)
	}

	folders := make([]FolderEntry, 0, len(grouped))
	for dir, fileList := range grouped {
		sort.Strings(fileList)
		folders = append(folders, FolderEntry{Name: dir, Role: folderRole(dir), Description: folderDescription(dir), Files: fileList})
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Name < folders[j].Name })
	return folders
}

// sortedPaths lists the files of a package in path order, so what is built from
// them does not depend on map iteration.
func sortedPaths(files map[string]string) []string {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
