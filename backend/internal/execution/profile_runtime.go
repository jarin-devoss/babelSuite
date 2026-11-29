package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/babelsuite/babelsuite/internal/platform"
	"github.com/babelsuite/babelsuite/internal/profiles"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/resource"
)

var errProfileSecretUnavailable = errors.New("profile secret unavailable")

type suiteProfilesReader interface {
	GetSuiteProfiles(suiteID string) (*profiles.SuiteProfiles, error)
}

type serviceSpec struct {
	Env     map[string]string
	Devices []string
	// Memory is the container memory ceiling for this step in bytes, 0 when the
	// profile does not set one. Like Devices, it is step configuration that
	// belongs to the profile rather than suite.star, so the same topology stays
	// portable between a laptop and a host with room for a large working set.
	Memory int64
	// MilliCPU is the step's CPU limit in thousandths of a core, 0 when the
	// profile does not set one — and an unset limit is no limit, as on the
	// Docker backend.
	MilliCPU int64
	// SecretRefs are secrets this step alone is given, and SecretEnv their
	// values once resolved. A profile's top-level secretRefs reach every step.
	SecretRefs []profiles.SecretReference
	SecretEnv  map[string]string
}

type profileRuntimeDocument struct {
	Env        map[string]string
	Services     map[string]serviceSpec
	ServiceNames []string
	SecretRefs   []profiles.SecretReference
	// AgentTags are the routing tags a backend must carry to run this
	// profile — agent.tags in the profile YAML.
	AgentTags []string
}

func (s *Service) resolveExecutionRuntimeOverlay(ctx context.Context, suiteID, profile string) (executionRuntimeOverlay, error) {
	settings, err := s.loadPlatformSettings()
	if err != nil {
		return executionRuntimeOverlay{}, fmt.Errorf("%w: could not load platform settings: %v", ErrProfileRuntime, err)
	}

	profileRuntime, err := s.resolveManagedProfileRuntime(suiteID, profile)
	if err != nil {
		return executionRuntimeOverlay{}, err
	}

	overlay := executionRuntimeOverlay{
		Env:          mergeRuntimeMaps(profileRuntime.Env, platformGlobalOverrideEnv(settings)),
		Services:     cloneServiceMap(profileRuntime.Services),
		ServiceNames: profileRuntime.ServiceNames,
		Secrets:      platform.SecretValues(settings),
	}

	if len(profileRuntime.SecretRefs) > 0 {
		secretEnv, err := resolveProfileSecrets(ctx, settings, profileRuntime.SecretRefs)
		if err != nil {
			return executionRuntimeOverlay{}, err
		}
		overlay.SecretEnv = secretEnv
		for _, value := range secretEnv {
			overlay.Secrets = append(overlay.Secrets, value)
		}
	}

	for name, spec := range overlay.Services {
		if len(spec.SecretRefs) == 0 {
			continue
		}
		secretEnv, err := resolveProfileSecrets(ctx, settings, spec.SecretRefs)
		if err != nil {
			return executionRuntimeOverlay{}, err
		}
		spec.SecretEnv = secretEnv
		overlay.Services[name] = spec
		for _, value := range secretEnv {
			overlay.Secrets = append(overlay.Secrets, value)
		}
	}

	return overlay, nil
}

// profileAgentTags returns the agent tags the profile requires, read when the
// run is launched — before secrets are resolved, so choosing a backend never
// waits on, or fails because of, a secret store. A profile that cannot be read
// requires none here; boot reports the real problem.
func (s *Service) profileAgentTags(suiteID, profile string) []string {
	runtime, err := s.resolveManagedProfileRuntime(suiteID, profile)
	if err != nil {
		return nil
	}
	return runtime.AgentTags
}

func (s *Service) resolveNodeRuntimeEnv(executionID string, node topologyNode) map[string]string {
	s.mu.Lock()
	item := s.executions[executionID]
	s.mu.Unlock()
	if item == nil {
		return cloneRuntimeMap(node.RuntimeEnv)
	}

	serviceEnv := item.runtime.serviceEnv(node)
	return mergeRuntimeMaps(
		item.runtime.Env,
		node.RuntimeEnv,
		serviceEnv,
		item.runtime.SecretEnv,
		item.runtime.serviceSecretEnv(node),
	)
}

func (s *Service) resolveNodeDevices(executionID string, node topologyNode) []string {
	s.mu.Lock()
	item := s.executions[executionID]
	s.mu.Unlock()
	if item == nil {
		return nil
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.ID)]; ok && len(spec.Devices) > 0 {
		return append([]string{}, spec.Devices...)
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.Name)]; ok && len(spec.Devices) > 0 {
		return append([]string{}, spec.Devices...)
	}
	return nil
}

// resolveNodeCPU returns the profile's CPU limit for this step in millicores,
// or 0 to leave it unlimited. Keyed by node id or name, like memory.
func (s *Service) resolveNodeCPU(executionID string, node topologyNode) int64 {
	s.mu.Lock()
	item := s.executions[executionID]
	s.mu.Unlock()
	if item == nil {
		return 0
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.ID)]; ok && spec.MilliCPU > 0 {
		return spec.MilliCPU
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.Name)]; ok && spec.MilliCPU > 0 {
		return spec.MilliCPU
	}
	return 0
}

// resolveNodeMemory returns the profile's memory ceiling for this step in
// bytes, or 0 to leave the runner on its default. A profile may key the entry
// by either the node id or its name, matching how env and devices are looked up.
func (s *Service) resolveNodeMemory(executionID string, node topologyNode) int64 {
	s.mu.Lock()
	item := s.executions[executionID]
	s.mu.Unlock()
	if item == nil {
		return 0
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.ID)]; ok && spec.Memory > 0 {
		return spec.Memory
	}
	if spec, ok := item.runtime.Services[strings.TrimSpace(node.Name)]; ok && spec.Memory > 0 {
		return spec.Memory
	}
	return 0
}

func (o executionRuntimeOverlay) serviceEnv(node topologyNode) map[string]string {
	if len(o.Services) == 0 {
		return nil
	}
	if spec, ok := o.Services[strings.TrimSpace(node.ID)]; ok && len(spec.Env) > 0 {
		return cloneRuntimeMap(spec.Env)
	}
	if spec, ok := o.Services[strings.TrimSpace(node.Name)]; ok && len(spec.Env) > 0 {
		return cloneRuntimeMap(spec.Env)
	}
	return nil
}

// serviceSecretEnv is the secrets the profile gives this step alone.
func (o executionRuntimeOverlay) serviceSecretEnv(node topologyNode) map[string]string {
	for _, name := range []string{node.ID, node.Name} {
		if spec, ok := o.Services[strings.TrimSpace(name)]; ok && len(spec.SecretEnv) > 0 {
			return cloneRuntimeMap(spec.SecretEnv)
		}
	}
	return nil
}

func (s *Service) resolveManagedProfileRuntime(suiteID, profile string) (profileRuntimeDocument, error) {
	reader, ok := s.suiteSource.(suiteProfilesReader)
	if !ok {
		return profileRuntimeDocument{}, nil
	}

	payload, err := reader.GetSuiteProfiles(suiteID)
	if err != nil {
		return profileRuntimeDocument{}, fmt.Errorf("%w: could not load managed profiles for suite %q: %v", ErrProfileRuntime, suiteID, err)
	}

	record := findProfileRecord(payload.Profiles, profile)
	if record == nil {
		return profileRuntimeDocument{}, nil
	}

	chain, err := resolveProfileChain(payload.Profiles, record.ID)
	if err != nil {
		return profileRuntimeDocument{}, fmt.Errorf("%w: %v", ErrProfileRuntime, err)
	}

	runtime := profileRuntimeDocument{
		Services: map[string]serviceSpec{},
	}

	for _, current := range chain {
		parsed, err := parseManagedProfileYAML(current.YAML)
		if err != nil {
			return profileRuntimeDocument{}, fmt.Errorf("%w: could not parse %s: %v", ErrProfileRuntime, current.FileName, err)
		}
		runtime.Env = mergeRuntimeMaps(runtime.Env, parsed.Env)
		runtime.Services = mergeServiceSpecs(runtime.Services, parsed.Services)
		runtime.ServiceNames = unionNames(runtime.ServiceNames, parsed.ServiceNames)
		runtime.SecretRefs = mergeSecretRefs(runtime.SecretRefs, parsed.SecretRefs, current.SecretRefs)
		// A child profile that names agent tags replaces its parent's: the
		// tags say where the run must go, and a union could ask for a
		// backend the child meant to move away from.
		if len(parsed.AgentTags) > 0 {
			runtime.AgentTags = append([]string{}, parsed.AgentTags...)
		}
	}

	return runtime, nil
}

func parseManagedProfileYAML(source string) (profileRuntimeDocument, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return profileRuntimeDocument{}, nil
	}

	var document map[string]any
	if err := yaml.Unmarshal([]byte(source), &document); err != nil {
		return profileRuntimeDocument{}, err
	}

	runtime := profileRuntimeDocument{
		Env:        scalarStringMap(document["env"]),
		Services:   map[string]serviceSpec{},
		SecretRefs: profiles.ExtractSecretRefsFromYAML(source),
	}

	if agentBlock, ok := document["agent"].(map[string]any); ok {
		if tags, ok := agentBlock["tags"].([]any); ok {
			for _, tag := range tags {
				if text, ok := tag.(string); ok && strings.TrimSpace(text) != "" {
					runtime.AgentTags = append(runtime.AgentTags, strings.TrimSpace(text))
				}
			}
		}
	}

	if netBlock, ok := document["network"].(map[string]any); ok {
		if mode, ok := netBlock["mode"].(string); ok {
			if err := profiles.ValidateNetworkMode(mode); err != nil {
				return profileRuntimeDocument{}, err
			}
		}
	}

	if services, ok := document["services"].(map[string]any); ok {
		for name, rawService := range services {
			runtime.ServiceNames = unionNames(runtime.ServiceNames, []string{strings.TrimSpace(name)})
			svcMap, ok := rawService.(map[string]any)
			if !ok {
				continue
			}
			entry := serviceSpec{
				Env: scalarStringMap(svcMap["env"]),
			}
			if raw, ok := svcMap["devices"].([]any); ok {
				for _, d := range raw {
					if s, ok := d.(string); ok && strings.TrimSpace(s) != "" {
						entry.Devices = append(entry.Devices, strings.TrimSpace(s))
					}
				}
			}
			entry.Memory = parseMemoryQuantity(svcMap["memory"])
			entry.MilliCPU = parseCPUQuantity(svcMap["cpu"])
			entry.SecretRefs = profiles.ParseSecretRefs(svcMap["secretRefs"])
			if len(entry.Env) > 0 || len(entry.Devices) > 0 || entry.Memory > 0 || entry.MilliCPU > 0 || len(entry.SecretRefs) > 0 {
				runtime.Services[strings.TrimSpace(name)] = entry
			}
		}
	}

	return runtime, nil
}

// unionNames is the names of both lists, each once, in order.
func unionNames(base, more []string) []string {
	for _, name := range more {
		if !slices.Contains(base, name) {
			base = append(base, name)
		}
	}
	return base
}

// parseMemoryQuantity reads a profile memory value into bytes using the same
// quantity grammar Kubernetes uses, so "2Gi", "512Mi", "2G" and a plain byte
// count all mean what an operator expects and the suite's own Kubernetes
// backend agrees with the Docker one. Anything unparseable yields 0, leaving
// the step on the default ceiling rather than silently granting or denying
// memory because of a typo.
func parseMemoryQuantity(raw any) int64 {
	var bytes int64
	switch value := raw.(type) {
	case int:
		bytes = int64(value)
	case int64:
		bytes = value
	case float64:
		bytes = int64(value)
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return 0
		}
		quantity, err := resource.ParseQuantity(text)
		if err != nil {
			return 0
		}
		bytes = quantity.Value()
	default:
		// Covers nil, booleans and nested YAML structures.
		return 0
	}
	// Every path lands here so a negative or zero count means "unset" rather
	// than travelling on as a limit no runtime would accept.
	if bytes <= 0 {
		return 0
	}
	return bytes
}

// parseCPUQuantity reads a profile cpu value into millicores with the
// Kubernetes CPU grammar — "2", "1.5", "500m" — so the Docker and Kubernetes
// backends read a profile the same way, as they do for memory. Anything
// unparseable, zero or negative yields 0: no limit, rather than a typo
// throttling a step to nothing.
func parseCPUQuantity(raw any) int64 {
	var milli int64
	switch value := raw.(type) {
	case int:
		milli = int64(value) * 1000
	case int64:
		milli = value * 1000
	case float64:
		milli = int64(value * 1000)
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return 0
		}
		quantity, err := resource.ParseQuantity(text)
		if err != nil {
			return 0
		}
		milli = quantity.MilliValue()
	default:
		return 0
	}
	if milli <= 0 {
		return 0
	}
	return milli
}

func resolveProfileChain(records []profiles.Record, selectedID string) ([]profiles.Record, error) {
	byID := make(map[string]profiles.Record, len(records))
	for _, record := range records {
		byID[strings.TrimSpace(record.ID)] = record
	}

	ordered := make([]profiles.Record, 0, len(records))
	visiting := map[string]bool{}
	visited := map[string]bool{}

	var visit func(string) error
	visit = func(id string) error {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		if visiting[id] {
			return fmt.Errorf("profile inheritance cycle detected at %q", id)
		}
		if visited[id] {
			return nil
		}

		record, ok := byID[id]
		if !ok {
			if id == "base" {
				return nil
			}
			return fmt.Errorf("base profile %q was not found", id)
		}

		visiting[id] = true
		if err := visit(record.ExtendsID); err != nil {
			return err
		}
		visiting[id] = false
		visited[id] = true
		ordered = append(ordered, record)
		return nil
	}

	if err := visit(selectedID); err != nil {
		return nil, err
	}

	return ordered, nil
}

func findProfileRecord(records []profiles.Record, fileName string) *profiles.Record {
	for index := range records {
		if strings.EqualFold(strings.TrimSpace(records[index].FileName), strings.TrimSpace(fileName)) {
			return &records[index]
		}
	}
	return nil
}

func platformGlobalOverrideEnv(settings *platform.PlatformSettings) map[string]string {
	if settings == nil || len(settings.Secrets.GlobalOverrides) == 0 {
		return nil
	}

	env := make(map[string]string, len(settings.Secrets.GlobalOverrides))
	for _, override := range settings.Secrets.GlobalOverrides {
		key := strings.TrimSpace(override.Key)
		if key == "" {
			continue
		}
		env[key] = platform.ResolveSecret(override.Value)
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

func mergeServiceSpecs(base, overlay map[string]serviceSpec) map[string]serviceSpec {
	if len(base) == 0 && len(overlay) == 0 {
		return nil
	}
	result := make(map[string]serviceSpec, len(base)+len(overlay))
	for k, v := range base {
		result[k] = v.clone()
	}
	for k, v := range overlay {
		existing := result[k]
		merged := serviceSpec{
			Env:        mergeRuntimeMaps(existing.Env, v.Env),
			Devices:    existing.Devices,
			Memory:     existing.Memory,
			MilliCPU:   existing.MilliCPU,
			SecretRefs: mergeSecretRefs(existing.SecretRefs, v.SecretRefs),
		}
		if len(v.Devices) > 0 {
			merged.Devices = append([]string{}, v.Devices...)
		}
		if v.Memory > 0 {
			merged.Memory = v.Memory
		}
		if v.MilliCPU > 0 {
			merged.MilliCPU = v.MilliCPU
		}
		result[k] = merged
	}
	return result
}

func cloneServiceMap(input map[string]serviceSpec) map[string]serviceSpec {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]serviceSpec, len(input))
	for name, spec := range input {
		output[name] = spec.clone()
	}
	return output
}

// clone copies a spec so that merging or resolving one run's never changes
// another's.
func (spec serviceSpec) clone() serviceSpec {
	spec.Env = cloneRuntimeMap(spec.Env)
	spec.Devices = append([]string{}, spec.Devices...)
	spec.SecretRefs = append([]profiles.SecretReference(nil), spec.SecretRefs...)
	spec.SecretEnv = cloneRuntimeMap(spec.SecretEnv)
	return spec
}

func mergeRuntimeMaps(items ...map[string]string) map[string]string {
	size := 0
	for _, item := range items {
		size += len(item)
	}
	if size == 0 {
		return nil
	}

	merged := make(map[string]string, size)
	for _, item := range items {
		for key, value := range item {
			merged[key] = value
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func mergeSecretRefs(base []profiles.SecretReference, overlays ...[]profiles.SecretReference) []profiles.SecretReference {
	total := len(base)
	for _, overlay := range overlays {
		total += len(overlay)
	}
	if total == 0 {
		return nil
	}

	ordered := make([]profiles.SecretReference, 0, total)
	indexByKey := make(map[string]int, total)
	appendRef := func(ref profiles.SecretReference) {
		key := strings.TrimSpace(ref.Key)
		if key == "" {
			return
		}
		if index, ok := indexByKey[key]; ok {
			ordered[index] = ref
			return
		}
		indexByKey[key] = len(ordered)
		ordered = append(ordered, ref)
	}

	for _, ref := range base {
		appendRef(ref)
	}
	for _, overlay := range overlays {
		for _, ref := range overlay {
			appendRef(ref)
		}
	}
	return ordered
}

func scalarStringMap(value any) map[string]string {
	items, ok := value.(map[string]any)
	if !ok || len(items) == 0 {
		return nil
	}

	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	result := make(map[string]string, len(items))
	for _, key := range keys {
		trimmedKey := strings.TrimSpace(key)
		if trimmedKey == "" {
			continue
		}
		switch typed := items[key].(type) {
		case nil:
			continue
		case string:
			result[trimmedKey] = typed
		default:
			result[trimmedKey] = fmt.Sprint(typed)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

var vaultBlockedNets = func() []*net.IPNet {
	ranges := []string{
		"0.0.0.0/8", "127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"169.254.0.0/16", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15",
		"240.0.0.0/4", "255.255.255.255/32",
		"::1/128", "fc00::/7", "fe80::/10", "::/128",
	}
	nets := make([]*net.IPNet, 0, len(ranges))
	for _, r := range ranges {
		if _, n, err := net.ParseCIDR(r); err == nil {
			nets = append(nets, n)
		}
	}
	return nets
}()

func isVaultBlockedIP(ip net.IP) bool {
	for _, n := range vaultBlockedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func validateVaultAddress(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid Vault address: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("Vault address scheme must be http or https")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if isVaultBlockedIP(ip) {
			return fmt.Errorf("Vault address must not target a private or reserved address")
		}
		return nil
	}
	addrs, err := net.LookupHost(host)
	if err != nil {
		return fmt.Errorf("Vault address host could not be resolved: %w", err)
	}
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && isVaultBlockedIP(ip) {
			return fmt.Errorf("Vault address resolves to a private or reserved address")
		}
	}
	return nil
}

func resolveProfileSecrets(ctx context.Context, settings *platform.PlatformSettings, refs []profiles.SecretReference) (map[string]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}

	resolver := platformSecretResolver{
		settings: settings,
		client:   &http.Client{Timeout: 5 * time.Second},
	}

	env := make(map[string]string, len(refs))
	for _, ref := range refs {
		key := strings.TrimSpace(ref.Key)
		if key == "" {
			continue
		}

		value, err := resolver.Resolve(ctx, ref)
		if err != nil {
			if errors.Is(err, errProfileSecretUnavailable) {
				continue
			}
			return nil, err
		}
		env[key] = value
	}
	if len(env) == 0 {
		return nil, nil
	}
	return env, nil
}

type platformSecretResolver struct {
	settings *platform.PlatformSettings
	client   *http.Client
}

func (r platformSecretResolver) Resolve(ctx context.Context, ref profiles.SecretReference) (string, error) {
	switch normalizeSecretProvider(ref.Provider, ref.Ref, r.settings) {
	case "vault":
		return r.resolveVault(ctx, ref)
	case "local":
		return r.resolveLocal(ref)
	default:
		return "", fmt.Errorf("%w: unsupported profile secret provider %q for %s", ErrProfileRuntime, ref.Provider, ref.Key)
	}
}

func (r platformSecretResolver) resolveLocal(ref profiles.SecretReference) (string, error) {
	key := strings.TrimSpace(ref.Key)
	if r.settings != nil {
		for _, override := range r.settings.Secrets.GlobalOverrides {
			if strings.EqualFold(strings.TrimSpace(override.Key), key) {
				return platform.ResolveSecret(override.Value), nil
			}
		}
	}

	for _, candidate := range localSecretEnvCandidates(ref) {
		if value, ok := os.LookupEnv(candidate); ok {
			return value, nil
		}
	}

	return "", fmt.Errorf("%w: could not resolve local secret %q", errProfileSecretUnavailable, ref.Ref)
}

func (r platformSecretResolver) resolveVault(ctx context.Context, ref profiles.SecretReference) (string, error) {
	if vaultUnavailable(r.settings) {
		return "", fmt.Errorf("%w: Vault is not configured", errProfileSecretUnavailable)
	}

	if provider := strings.ToLower(strings.TrimSpace(r.settings.Secrets.Provider)); provider != "" && provider != "vault" && provider != "none" {
		return "", fmt.Errorf("%w: platform secrets provider %q cannot resolve Vault references", ErrProfileRuntime, r.settings.Secrets.Provider)
	}

	address := strings.TrimSpace(r.settings.Secrets.VaultAddress)
	if address == "" {
		return "", fmt.Errorf("%w: Vault address is not configured", ErrProfileRuntime)
	}

	token, ok := firstEnvValue("BABELSUITE_VAULT_TOKEN", "VAULT_TOKEN")
	if !ok {
		return "", fmt.Errorf("%w: VAULT_TOKEN or BABELSUITE_VAULT_TOKEN is required to resolve Vault secret %q", ErrProfileRuntime, ref.Key)
	}

	secretPath, field, err := normalizeVaultRef(ref.Ref, r.settings.Secrets.SecretPrefix)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrProfileRuntime, err)
	}

	if err := validateVaultAddress(address); err != nil {
		return "", fmt.Errorf("%w: %v", ErrProfileRuntime, err)
	}

	target, err := url.JoinPath(strings.TrimRight(address, "/"), "v1", secretPath)
	if err != nil {
		return "", fmt.Errorf("%w: invalid Vault address %q", ErrProfileRuntime, address)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", fmt.Errorf("%w: could not build Vault request", ErrProfileRuntime)
	}
	req.Header.Set("X-Vault-Token", token)
	if namespace := strings.TrimSpace(r.settings.Secrets.VaultNamespace); namespace != "" {
		req.Header.Set("X-Vault-Namespace", namespace)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: Vault lookup failed for %q: %v", ErrProfileRuntime, ref.Key, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = resp.Status
		}
		return "", fmt.Errorf("%w: Vault lookup failed for %q: %s", ErrProfileRuntime, ref.Key, detail)
	}

	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("%w: could not decode Vault response for %q", ErrProfileRuntime, ref.Key)
	}

	value, err := extractVaultSecretValue(payload, ref.Key, field)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrProfileRuntime, err)
	}
	return value, nil
}

func vaultUnavailable(settings *platform.PlatformSettings) bool {
	if settings == nil {
		return true
	}

	provider := strings.ToLower(strings.TrimSpace(settings.Secrets.Provider))
	switch provider {
	case "none":
		return true
	case "":
		return strings.TrimSpace(settings.Secrets.VaultAddress) == "" &&
			strings.TrimSpace(settings.Secrets.VaultNamespace) == "" &&
			strings.TrimSpace(settings.Secrets.VaultRole) == "" &&
			strings.TrimSpace(settings.Secrets.SecretPrefix) == ""
	default:
		return false
	}
}

func normalizeSecretProvider(provider, ref string, settings *platform.PlatformSettings) string {
	lowerProvider := strings.ToLower(strings.TrimSpace(provider))
	switch {
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(ref)), "vault://"):
		return "vault"
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(ref)), "secrets://"):
		return "local"
	case strings.Contains(lowerProvider, "vault"):
		return "vault"
	case strings.Contains(lowerProvider, "local"):
		return "local"
	case lowerProvider == "" && settings != nil && strings.EqualFold(strings.TrimSpace(settings.Secrets.Provider), "vault"):
		return "vault"
	default:
		return lowerProvider
	}
}

func normalizeVaultRef(rawRef, prefix string) (string, string, error) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return "", "", fmt.Errorf("Vault secret reference is empty")
	}

	ref = strings.TrimPrefix(ref, "vault://")
	pathPart := ref
	field := ""
	if hash := strings.Index(pathPart, "#"); hash >= 0 {
		field = strings.TrimSpace(pathPart[hash+1:])
		pathPart = pathPart[:hash]
	}

	pathPart = strings.Trim(strings.TrimSpace(pathPart), "/")
	if pathPart == "" {
		return "", "", fmt.Errorf("Vault secret reference %q is missing a path", rawRef)
	}

	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix != "" && !strings.HasPrefix(pathPart, prefix) {
		mount := prefix
		if slash := strings.Index(mount, "/"); slash >= 0 {
			mount = mount[:slash]
		}
		if mount == "" || !strings.HasPrefix(pathPart, mount+"/") {
			pathPart = prefix + "/" + pathPart
		}
	}

	return path.Clean(pathPart), field, nil
}

func extractVaultSecretValue(payload map[string]any, envKey, explicitField string) (string, error) {
	data, ok := payload["data"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("Vault response is missing data for %q", envKey)
	}

	if nested, ok := data["data"].(map[string]any); ok {
		return selectSecretField(nested, envKey, explicitField)
	}
	return selectSecretField(data, envKey, explicitField)
}

func selectSecretField(values map[string]any, envKey, explicitField string) (string, error) {
	if len(values) == 0 {
		return "", fmt.Errorf("secret payload for %q is empty", envKey)
	}

	candidates := make([]string, 0, 8)
	addCandidate := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		for _, existing := range candidates {
			if existing == candidate {
				return
			}
		}
		candidates = append(candidates, candidate)
	}

	addCandidate(explicitField)
	addCandidate(envKey)
	addCandidate(strings.ToLower(envKey))
	addCandidate(strings.ToLower(strings.ReplaceAll(envKey, "_", "-")))
	addCandidate(strings.ToLower(strings.ReplaceAll(envKey, "-", "_")))
	addCandidate("value")
	addCandidate("secret")
	addCandidate("token")

	for _, candidate := range candidates {
		if value, ok := lookupScalarValue(values, candidate); ok {
			return value, nil
		}
	}

	scalarValues := make([]string, 0, len(values))
	for _, raw := range values {
		if value, ok := scalarString(raw); ok {
			scalarValues = append(scalarValues, value)
		}
	}
	if len(scalarValues) == 1 {
		return scalarValues[0], nil
	}

	return "", fmt.Errorf("could not choose a field for secret %q", envKey)
}

func lookupScalarValue(values map[string]any, candidate string) (string, bool) {
	if raw, ok := values[candidate]; ok {
		return scalarString(raw)
	}
	for key, raw := range values {
		if strings.EqualFold(strings.TrimSpace(key), strings.TrimSpace(candidate)) {
			return scalarString(raw)
		}
	}
	return "", false
}

func scalarString(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case fmt.Stringer:
		return typed.String(), true
	case bool, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(typed), true
	default:
		return "", false
	}
}

// localSecretEnvCandidates names the server variables a local reference may
// read. Any signed-in user can edit a profile, so only the operator's secrets
// namespace is looked in: never the server's own variables.
func localSecretEnvCandidates(ref profiles.SecretReference) []string {
	pathRef := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref.Ref), "secrets://"))
	names := []string{sanitizeEnvToken(ref.Key), sanitizeEnvToken(pathRef)}
	if slash := strings.LastIndex(pathRef, "/"); slash >= 0 && slash+1 < len(pathRef) {
		names = append(names, sanitizeEnvToken(pathRef[slash+1:]))
	}
	var candidates []string
	for _, name := range names {
		if name = strings.Trim(name, "_"); name != "" {
			candidates = append(candidates, platform.SecretVariablePrefix+name)
		}
	}

	ordered := make([]string, 0, len(candidates))
	seen := map[string]struct{}{}
	for _, candidate := range candidates {
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		ordered = append(ordered, candidate)
	}
	return ordered
}

func sanitizeEnvToken(value string) string {
	replacer := strings.NewReplacer("/", "_", "-", "_", ".", "_", ":", "_")
	value = replacer.Replace(strings.TrimSpace(value))
	return strings.ToUpper(value)
}

func firstEnvValue(keys ...string) (string, bool) {
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			return value, true
		}
	}
	return "", false
}
