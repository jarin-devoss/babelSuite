package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/babelsuite/babelsuite/internal/catalog"
	"github.com/babelsuite/babelsuite/internal/mocking"
	"github.com/babelsuite/babelsuite/internal/platform"
	"github.com/babelsuite/babelsuite/internal/suites"
	"gopkg.in/yaml.v3"
)

type suiteSettingsReader interface {
	Load() (*platform.PlatformSettings, error)
}

type suiteWorkspaceReader interface {
	List() []suites.Definition
	Get(id string) (*suites.Definition, error)
}

type catalogSuiteReader struct {
	catalog      catalog.Reader
	settings     suiteSettingsReader
	workspace    suiteWorkspaceReader
	client       *http.Client
	mu           sync.RWMutex
	cache        map[string]*suites.Definition
	ready        chan struct{}
	moduleMu      sync.RWMutex
	moduleCache   map[string]map[string]string
	moduleByName  map[string]map[string]string
}

func newCatalogSuiteReader(cat catalog.Reader, settings suiteSettingsReader, workspace suiteWorkspaceReader) *catalogSuiteReader {
	r := &catalogSuiteReader{
		catalog:     cat,
		settings:    settings,
		workspace:   workspace,
		client:      &http.Client{Timeout: 15 * time.Second},
		cache:       make(map[string]*suites.Definition),
		ready:       make(chan struct{}),
		moduleCache:  make(map[string]map[string]string),
		moduleByName: make(map[string]map[string]string),
	}
	go func() {
		r.warmCache()
		close(r.ready)
	}()
	return r
}

// Refresh re-reads every suite and module from the registries. A package pushed
// after the server started is then found without a restart: the registry sync
// endpoint calls it. The new catalog is built beside the old one and swapped in
// whole, so a run that starts meanwhile resolves against a complete catalog (the
// old one until the swap), never a half-filled one, and a suite that was removed
// or rewritten does not linger.
func (r *catalogSuiteReader) Refresh() {
	r.swapCache(r.loadCatalog())
	r.moduleMu.Lock()
	r.moduleCache = make(map[string]map[string]string)
	r.moduleByName = make(map[string]map[string]string)
	r.moduleMu.Unlock()
}

// Ready reports whether the catalog has been read from the registries once.
func (r *catalogSuiteReader) Ready() bool {
	select {
	case <-r.ready:
		return true
	default:
		return false
	}
}

// waitReady blocks a read until the first catalog load has finished, for at most
// as long as that load may take, so a run launched just after start does not
// resolve its imports against an empty catalog.
func (r *catalogSuiteReader) waitReady() {
	select {
	case <-r.ready:
	case <-time.After(catalogWarmTimeout):
	}
}

const catalogWarmTimeout = 2 * time.Minute

func (r *catalogSuiteReader) warmCache() {
	r.swapCache(r.loadCatalog())
}

func (r *catalogSuiteReader) swapCache(next map[string]*suites.Definition) {
	if next == nil {
		// The registry could not be listed: keep what is known rather than
		// replacing it with nothing.
		return
	}
	r.mu.Lock()
	r.cache = next
	r.mu.Unlock()
}

// loadCatalog reads every suite package from the registries and resolves each
// one's topology against the rest. It returns nil when the registries cannot be
// listed.
func (r *catalogSuiteReader) loadCatalog() map[string]*suites.Definition {
	ctx, cancel := context.WithTimeout(context.Background(), catalogWarmTimeout)
	defer cancel()

	packages, err := r.catalog.ListPackages(ctx)
	if err != nil {
		return nil
	}

	next := make(map[string]*suites.Definition)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, pkg := range packages {
		if pkg.Kind != "suite" {
			continue
		}
		wg.Add(1)
		go func(p catalog.Package) {
			defer wg.Done()
			def := r.buildDefinition(ctx, p)
			if def == nil {
				return
			}
			mu.Lock()
			next[p.ID] = def
			mu.Unlock()
		}(pkg)
	}
	wg.Wait()

	catalogList := make([]suites.Definition, 0, len(next))
	for _, def := range next {
		catalogList = append(catalogList, *def)
	}
	for id, def := range next {
		resolved := suites.ResolveDefinitionTopology(*def, catalogList)
		next[id] = &resolved
	}
	return next
}

func (r *catalogSuiteReader) buildDefinition(ctx context.Context, pkg catalog.Package) *suites.Definition {
	def := suites.Definition{
		ID:          pkg.ID,
		Title:       pkg.Title,
		Description: pkg.Description,
		Repository:  pkg.Repository,
		Owner:       pkg.Owner,
		Provider:    pkg.Provider,
		Version:     pkg.Version,
		Status:      pkg.Status,
		Score:       pkg.Score,
		PullCommand: pkg.PullCommand,
		ForkCommand: pkg.ForkCommand,
		Tags:        append([]string{}, pkg.Tags...),
		Modules:     append([]string{}, pkg.Modules...),
	}

	files, err := r.pullOCIFiles(ctx, pkg)
	if err != nil || len(files) == 0 {
		return &def
	}

	applyOCIMetadata(&def, files)
	def.SuiteStar = files["suite.star"]
	def.Profiles = suites.ProfilesFromFiles(files)
	def.Folders = suites.FoldersFromFiles(files)
	def.SourceFiles = suites.SourceFilesFromMap(files)

	// Parse mock surfaces: full suites.APISurface (with MockPath + MockMetadata) for
	// the mock engine, and apisix.SurfaceConfig for the gateway YAML generator.
	def.APISurfaces = suites.SurfacesFromFiles(files)
	surfaces := parseAPISurfaces(pkg.ID, files)

	plugins := r.loadCustomPlugins()
	if gatewayYAML := apisix.RenderStandaloneConfig(apisix.SuiteConfig{
		ID:            pkg.ID,
		APISurfaces:   surfaces,
		CustomPlugins: plugins,
	}); gatewayYAML != "" {
		def.SourceFiles = append(def.SourceFiles, suites.SourceFile{
			Path:     "gateway/apisix.yaml",
			Language: "yaml",
			Content:  gatewayYAML,
		})
		def.Folders = append(def.Folders, suites.FolderEntry{
			Name:  "gateway",
			Files: []string{"apisix.yaml"},
		})
	}

	return &def
}

func applyOCIMetadata(def *suites.Definition, files map[string]string) {
	content, ok := files["metadata.yaml"]
	if !ok || content == "" {
		return
	}
	var doc struct {
		Metadata struct {
			Title string `yaml:"title"`
		} `yaml:"metadata"`
		Spec struct {
			Description string `yaml:"description"`
			Owner       string `yaml:"owner"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return
	}
	if t := strings.TrimSpace(doc.Metadata.Title); t != "" {
		def.Title = t
	}
	if d := strings.TrimSpace(doc.Spec.Description); d != "" {
		def.Description = d
	}
	if o := strings.TrimSpace(doc.Spec.Owner); o != "" {
		def.Owner = o
	}
}

func (r *catalogSuiteReader) cachedCatalog() []suites.Definition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]suites.Definition, 0, len(r.cache))
	for _, def := range r.cache {
		out = append(out, *def)
	}
	return out
}

// ── APISIX gateway config generation ─────────────────────────────────────────

func buildGatewayConfig(suiteID string, files map[string]string, plugins []apisix.CustomPluginConfig) string {
	return apisix.RenderStandaloneConfig(apisix.SuiteConfig{
		ID:            suiteID,
		APISurfaces:   parseAPISurfaces(suiteID, files),
		CustomPlugins: plugins,
	})
}

func (r *catalogSuiteReader) loadCustomPlugins() []apisix.CustomPluginConfig {
	if r.settings == nil {
		return nil
	}
	settings, err := r.settings.Load()
	if err != nil || settings == nil {
		return nil
	}
	out := make([]apisix.CustomPluginConfig, 0, len(settings.Plugins))
	for _, p := range settings.Plugins {
		out = append(out, apisix.CustomPluginConfig{
			Name:    p.Name,
			Trigger: p.Trigger,
			Lua:     p.Lua,
		})
	}
	return out
}

func parseAPISurfaces(suiteID string, files map[string]string) []apisix.SurfaceConfig {
	type rawOp struct {
		id          string
		surfaceID   string
		adapter     string
		resolverURL string
		runtimeURL  string
	}

	// Step 1 — collect operations from mock/*.metadata.yaml
	var ops []rawOp
	for path, content := range files {
		if !strings.HasPrefix(path, "mock/") || !strings.HasSuffix(path, ".metadata.yaml") {
			continue
		}
		var doc struct {
			Metadata struct {
				OperationID string `yaml:"operationId"`
			} `yaml:"metadata"`
			Spec struct {
				Adapter     string `yaml:"adapter"`
				ResolverURL string `yaml:"resolverUrl"`
				RuntimeURL  string `yaml:"runtimeUrl"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			continue
		}
		opID := strings.TrimSpace(doc.Metadata.OperationID)
		resolverURL := strings.TrimSpace(doc.Spec.ResolverURL)
		if opID == "" || resolverURL == "" {
			continue
		}
		// resolverUrl = /internal/mock-data/{suite}/{surface}/{op}
		parts := strings.Split(strings.Trim(resolverURL, "/"), "/")
		if len(parts) < 5 {
			continue
		}
		ops = append(ops, rawOp{
			id:          opID,
			surfaceID:   parts[3],
			adapter:     strings.ToLower(strings.TrimSpace(doc.Spec.Adapter)),
			resolverURL: resolverURL,
			runtimeURL:  strings.TrimSpace(doc.Spec.RuntimeURL),
		})
	}
	if len(ops) == 0 {
		return nil
	}

	// Step 2 — parse OpenAPI specs: operationId → {method, path, summary, host}
	type opDetail struct {
		method  string
		path    string
		summary string
		host    string
	}
	apiMap := make(map[string]opDetail)
	globalHost := ""
	for filePath, content := range files {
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
		for apiPath, methods := range doc.Paths {
			for httpMethod, op := range methods {
				key := suites.NormalizeOpKey(op.OperationID)
				if key == "" {
					continue
				}
				apiMap[key] = opDetail{
					method:  strings.ToUpper(httpMethod),
					path:    apiPath,
					summary: strings.TrimSpace(op.Summary),
					host:    host,
				}
			}
		}
	}

	// Step 3 — collect proto files (path → content)
	protoFiles := make(map[string]string)
	for filePath, content := range files {
		if strings.HasPrefix(filePath, "api/") && strings.HasSuffix(filePath, ".proto") {
			protoFiles[filePath] = content
		}
	}

	// Step 4 — detect SOAP (WSDL present anywhere in api/)
	hasWSDL := false
	for filePath := range files {
		if strings.HasSuffix(strings.ToLower(filePath), ".wsdl") {
			hasWSDL = true
			break
		}
	}

	// Step 5 — group operations by surface, preserving first-seen order
	type surfaceGroup struct {
		adapter string
		ops     []rawOp
	}
	groupMap := make(map[string]*surfaceGroup)
	var order []string
	for _, op := range ops {
		if _, ok := groupMap[op.surfaceID]; !ok {
			groupMap[op.surfaceID] = &surfaceGroup{adapter: op.adapter}
			order = append(order, op.surfaceID)
		}
		groupMap[op.surfaceID].ops = append(groupMap[op.surfaceID].ops, op)
	}

	// Step 6 — build apisix.SurfaceConfig for each group
	var result []apisix.SurfaceConfig
	for _, surfaceID := range order {
		grp := groupMap[surfaceID]
		protocol := gatewayProtocol(grp.adapter, hasWSDL)
		mockHost := ""

		var apiOps []apisix.OperationConfig
		for _, op := range grp.ops {
			detail := apiMap[suites.NormalizeOpKey(op.id)]
			if mockHost == "" && detail.host != "" {
				mockHost = detail.host
			}

			method := detail.method
			name := detail.path
			summary := detail.summary
			if method == "" {
				method = gatewayDefaultMethod(op.adapter)
			}
			if name == "" {
				name = "/" + op.id
			}

			contractPath := ""
			if op.adapter == "grpc" {
				contractPath, _ = protoForOperation(op.id, protoFiles)
			}

			apiOps = append(apiOps, apisix.OperationConfig{
				ID:              op.id,
				Method:          method,
				Name:            name,
				Summary:         summary,
				ContractPath:    contractPath,
				MockMetadata: apisix.OperationMetadataConfig{
					Adapter: op.adapter,
				},
			})
		}

		if mockHost == "" {
			mockHost = globalHost
		}
		result = append(result, apisix.SurfaceConfig{
			ID:         surfaceID,
			Protocol:   protocol,
			MockHost:   mockHost,
			Operations: apiOps,
		})
	}
	return result
}

func gatewayProtocol(adapter string, hasWSDL bool) string {
	switch adapter {
	case "grpc":
		return "gRPC"
	case "async":
		return "Async"
	default:
		if hasWSDL {
			return "SOAP"
		}
		return "REST"
	}
}

func gatewayDefaultMethod(adapter string) string {
	switch adapter {
	case "grpc":
		return "RPC"
	case "async":
		return "EVENT"
	default:
		return "POST"
	}
}

// protoForOperation finds the proto file whose content contains a matching rpc
// method (derived by converting operationId to PascalCase) and returns the
// contractPath + content needed by the gRPC renderer.
func protoForOperation(operationID string, protoFiles map[string]string) (contractPath, content string) {
	method := toPascalCase(operationID)
	for filePath, fc := range protoFiles {
		if strings.Contains(fc, "rpc "+method) {
			return filePath + "#" + method, fc
		}
	}
	// fallback: first proto, no method anchor
	for filePath, fc := range protoFiles {
		return filePath, fc
	}
	return "", ""
}

func toPascalCase(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		}
	}
	return strings.Join(parts, "")
}

func (r *catalogSuiteReader) List() []suites.Definition {
	r.waitReady()
	r.mu.RLock()
	result := make([]suites.Definition, 0, len(r.cache))
	for _, def := range r.cache {
		result = append(result, suites.CloneDefinition(*def))
	}
	r.mu.RUnlock()

	if r.workspace != nil {
		catalogIDs := make(map[string]struct{}, len(result))
		for _, d := range result {
			catalogIDs[d.ID] = struct{}{}
		}
		for _, d := range r.workspace.List() {
			if _, exists := catalogIDs[d.ID]; !exists {
				result = append(result, d)
			}
		}
	}

	return result
}

func (r *catalogSuiteReader) Get(id string) (*suites.Definition, error) {
	r.waitReady()
	id = strings.TrimSpace(id)

	r.mu.RLock()
	cached := r.cache[id]
	r.mu.RUnlock()
	if cached != nil {
		clone := suites.CloneDefinition(*cached)
		return &clone, nil
	}

	pkg, err := r.catalog.GetPackage(context.Background(), id)
	if err != nil {
		if r.workspace != nil {
			return r.workspace.Get(id)
		}
		return nil, suites.ErrNotFound
	}

	def := r.buildDefinition(context.Background(), *pkg)
	if def == nil {
		return nil, suites.ErrNotFound
	}

	resolved := suites.ResolveDefinitionTopology(*def, r.cachedCatalog())
	r.mu.Lock()
	r.cache[id] = &resolved
	r.mu.Unlock()

	clone := suites.CloneDefinition(resolved)
	return &clone, nil
}

func (r *catalogSuiteReader) Resolve(ref string) (*suites.Definition, error) {
	return r.Get(ref)
}

func (r *catalogSuiteReader) ResolveModuleFiles(name string) (map[string]string, error) {
	r.moduleMu.RLock()
	if cached, ok := r.moduleByName[name]; ok {
		r.moduleMu.RUnlock()
		return cached, nil
	}
	r.moduleMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	packages, err := r.catalog.ListPackages(ctx)
	if err != nil {
		return nil, err
	}
	needle := "/babelsuite/" + name
	for _, pkg := range packages {
		if pkg.Kind == "stdlib" && strings.HasSuffix(strings.ToLower(pkg.Repository), strings.ToLower(needle)) {
			files, err := r.pullOCIFiles(ctx, pkg)
			if err != nil {
				return nil, err
			}
			r.moduleMu.Lock()
			r.moduleByName[name] = files
			r.moduleMu.Unlock()
			return files, nil
		}
	}
	return nil, fmt.Errorf("module @babelsuite/%s not found in catalog", name)
}

// ── Suite handler adapter ─────────────────────────────────────────────────────

type suiteRegistrar interface {
	Register(req suites.RegisterRequest) (suites.Definition, error)
}

type catalogSuiteHandler struct {
	reader    *catalogSuiteReader
	registrar suiteRegistrar
}

func newCatalogSuiteHandler(reader *catalogSuiteReader, registrar suiteRegistrar) *catalogSuiteHandler {
	return &catalogSuiteHandler{reader: reader, registrar: registrar}
}

func (h *catalogSuiteHandler) List() []suites.Definition { return h.reader.List() }
// Get is the suite the suite page shows, with each mock operation's examples
// worked out. The mock engine reads the suite without them.
func (h *catalogSuiteHandler) Get(id string) (*suites.Definition, error) {
	definition, err := h.reader.Get(id)
	if err != nil {
		return nil, err
	}
	return withExchangePreviews(definition), nil
}

func withExchangePreviews(definition *suites.Definition) *suites.Definition {
	definition.APISurfaces = mocking.RenderExchangePreviews(*definition, definition.APISurfaces)
	return definition
}
func (h *catalogSuiteHandler) Register(req suites.RegisterRequest) (suites.Definition, error) {
	return h.registrar.Register(req)
}

// ── OCI layer pulling ─────────────────────────────────────────────────────────

type ociManifest struct {
	Layers []struct {
		Digest string `json:"digest"`
		Size   int    `json:"size"`
	} `json:"layers"`
}

func (r *catalogSuiteReader) pullOCIFiles(ctx context.Context, pkg catalog.Package) (map[string]string, error) {
	host, repoPath, err := splitRepository(pkg.Repository)
	if err != nil {
		return nil, err
	}

	version := strings.TrimSpace(pkg.Version)
	if version == "" {
		version = "latest"
	}

	reg := r.findRegistry(host)
	baseURL := "http://" + host
	if reg != nil && strings.TrimSpace(reg.RegistryURL) != "" {
		baseURL = strings.TrimRight(reg.RegistryURL, "/")
	}

	manifest, err := r.fetchManifest(ctx, baseURL, repoPath, version, reg)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	if len(manifest.Layers) == 0 {
		return nil, fmt.Errorf("no layers in manifest")
	}

	digest := manifest.Layers[0].Digest

	r.moduleMu.RLock()
	cached, hit := r.moduleCache[digest]
	r.moduleMu.RUnlock()
	if hit {
		return cached, nil
	}

	files, err := r.fetchAndExtractLayer(ctx, baseURL, repoPath, digest, reg)
	if err != nil {
		return nil, err
	}

	r.moduleMu.Lock()
	r.moduleCache[digest] = files
	r.moduleMu.Unlock()

	return files, nil
}

func (r *catalogSuiteReader) fetchManifest(ctx context.Context, baseURL, repoPath, tag string, reg *platform.OCIRegistry) (*ociManifest, error) {
	target := baseURL + "/v2/" + encodeRepoPath(repoPath) + "/manifests/" + url.PathEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json")
	applyAuth(req, reg)

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest returned %s", resp.Status)
	}

	var m ociManifest
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *catalogSuiteReader) fetchAndExtractLayer(ctx context.Context, baseURL, repoPath, digest string, reg *platform.OCIRegistry) (map[string]string, error) {
	target := baseURL + "/v2/" + encodeRepoPath(repoPath) + "/blobs/" + digest
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	applyAuth(req, reg)

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("blob returned %s", resp.Status)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer gz.Close()

	files := make(map[string]string)
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 2<<20))
		if err != nil {
			return nil, err
		}
		files[hdr.Name] = string(data)
	}
	return files, nil
}

func (r *catalogSuiteReader) findRegistry(host string) *platform.OCIRegistry {
	if r.settings == nil {
		return nil
	}
	settings, err := r.settings.Load()
	if err != nil || settings == nil {
		return nil
	}
	for i := range settings.Registries {
		reg := &settings.Registries[i]
		regURL := strings.TrimRight(strings.TrimSpace(reg.RegistryURL), "/")
		if strings.HasSuffix(regURL, "://"+host) || strings.HasSuffix(regURL, host) {
			return reg
		}
	}
	return nil
}

// ── helpers ───────────────────────────────────────────────────────────────────

func splitRepository(repository string) (host, path string, err error) {
	repository = strings.TrimSpace(repository)
	if repository == "" {
		return "", "", fmt.Errorf("empty repository")
	}
	if strings.Contains(repository, "://") {
		parsed, e := url.Parse(repository)
		if e != nil {
			return "", "", e
		}
		return parsed.Host, strings.Trim(parsed.Path, "/"), nil
	}
	slash := strings.Index(repository, "/")
	if slash < 0 {
		return "", "", fmt.Errorf("repository %q has no path", repository)
	}
	candidate := repository[:slash]
	if strings.Contains(candidate, ".") || strings.Contains(candidate, ":") || strings.EqualFold(candidate, "localhost") {
		return candidate, strings.Trim(repository[slash+1:], "/"), nil
	}
	return "", "", fmt.Errorf("cannot determine registry host from %q", repository)
}

func encodeRepoPath(repoPath string) string {
	parts := strings.Split(strings.Trim(repoPath, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func applyAuth(req *http.Request, reg *platform.OCIRegistry) {
	if reg == nil {
		return
	}
	user := strings.TrimSpace(reg.Username)
	secret := strings.TrimSpace(platform.ResolveSecret(reg.Secret))
	if user != "" && secret != "" && !strings.Contains(secret, "://") {
		req.SetBasicAuth(user, secret)
	}
}

