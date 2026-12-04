package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

type Config struct {
	Application struct {
		Name        string `yaml:"name"`
		Environment string `yaml:"environment"`
	} `yaml:"application"`
	HTTP struct {
		Address         string   `yaml:"address"`
		ReadTimeout     Duration `yaml:"read_timeout"`
		WriteTimeout    Duration `yaml:"write_timeout"`
		ShutdownTimeout Duration `yaml:"shutdown_timeout"`
	} `yaml:"http"`
	Database struct {
		Path string `yaml:"path"`
	} `yaml:"database"`
	Redis struct {
		Address     string `yaml:"address"`
		PasswordEnv string `yaml:"password_env"`
		DB          int    `yaml:"db"`
		Namespace   string `yaml:"namespace"`
	} `yaml:"redis"`
	Queue struct {
		Concurrency int      `yaml:"concurrency"`
		MaxRetry    int      `yaml:"max_retry"`
		RetryDelay  Duration `yaml:"retry_delay"`
	} `yaml:"queue"`
	GitHub struct {
		APIURL         string   `yaml:"api_url"`
		TokenEnv       string   `yaml:"token_env"`
		RequestTimeout Duration `yaml:"request_timeout"`
		PerPage        int      `yaml:"per_page"`
		Repos          []Repo   `yaml:"repos"`
	} `yaml:"github"`
	Telegram struct {
		Enabled        bool     `yaml:"enabled"`
		TokenEnv       string   `yaml:"token_env"`
		AllowedUserIDs []int64  `yaml:"allowed_user_ids"`
		AllowedChatIDs []int64  `yaml:"allowed_chat_ids"`
		PollTimeout    Duration `yaml:"poll_timeout"`
	} `yaml:"telegram"`
	Publisher struct {
		StagingDir               string `yaml:"staging_dir"`
		Enabled                  bool   `yaml:"enabled"`
		ProductionPublishEnabled bool   `yaml:"production_publish_enabled"`
	} `yaml:"publisher"`
	Logging struct {
		Level string `yaml:"level"`
	} `yaml:"logging"`
}
type Repo struct {
	Owner     string   `yaml:"owner"`
	Name      string   `yaml:"name"`
	Branch    string   `yaml:"branch"`
	Profile   string   `yaml:"profile"`
	Upstream  string   `yaml:"upstream"`
	Include   []string `yaml:"include"`
	Exclude   []string `yaml:"exclude"`
	Semantics string   `yaml:"semantics"`
	Outputs   []string `yaml:"outputs"`
}

func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	d := yaml.NewDecoder(strings.NewReader(string(b)))
	d.KnownFields(true)
	if err = d.Decode(&c); err != nil {
		return c, fmt.Errorf("decode config: %w", err)
	}
	var trailing any
	if err = d.Decode(&trailing); err == nil {
		return c, errors.New("config must contain exactly one YAML document")
	} else if !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("decode trailing config document: %w", err)
	}
	if err = c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}
func (c Config) Validate() error {
	if c.Application.Name == "" {
		return errors.New("application.name is required")
	}
	if c.HTTP.Address == "" || c.Database.Path == "" || c.Redis.Address == "" {
		return errors.New("http.address, database.path and redis.address are required")
	}
	if c.Queue.Concurrency < 1 || c.Queue.MaxRetry < 0 {
		return errors.New("invalid queue concurrency or max_retry")
	}
	if c.GitHub.PerPage < 1 || c.GitHub.PerPage > 100 {
		return errors.New("github.per_page must be 1..100")
	}
	if c.Publisher.ProductionPublishEnabled {
		return errors.New("production publishing is intentionally disabled in this build")
	}
	seen := map[string]bool{}
	for _, r := range c.GitHub.Repos {
		if r.Owner == "" || r.Name == "" || r.Branch == "" {
			return errors.New("each github repo requires owner, name and branch")
		}
		k := strings.ToLower(r.Owner + "/" + r.Name)
		if seen[k] {
			return fmt.Errorf("duplicate repository: %s", k)
		}
		seen[k] = true
	}
	return nil
}
func Env(name string) string { return strings.TrimSpace(os.Getenv(name)) }

// LoadRepositoryManifest loads the authoritative per-repository ingestion and
// analysis policy, including source semantics and declared output artifacts.
func LoadRepositoryManifest(path string) ([]Repo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var manifest struct {
		Version int    `yaml:"version"`
		Repos   []Repo `yaml:"repositories"`
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(b)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("decode repository manifest: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return nil, errors.New("repository manifest must contain exactly one YAML document")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decode trailing repository manifest document: %w", err)
	}
	if manifest.Version != 1 {
		return nil, fmt.Errorf("unsupported repository manifest version %d", manifest.Version)
	}
	if len(manifest.Repos) == 0 {
		return nil, errors.New("repository manifest is empty")
	}
	seen := map[string]bool{}
	for i, r := range manifest.Repos {
		if r.Owner == "" || r.Name == "" || r.Branch == "" || r.Profile == "" || strings.TrimSpace(r.Semantics) == "" {
			return nil, fmt.Errorf("repository manifest entry %d requires owner, name, branch, profile and semantics", i)
		}
		key := strings.ToLower(r.Owner + "/" + r.Name)
		if seen[key] {
			return nil, fmt.Errorf("duplicate repository manifest entry %s", key)
		}
		seen[key] = true
		if strings.ContainsAny(r.Owner+r.Name+r.Branch+r.Profile, "\r\n\t ") {
			return nil, fmt.Errorf("repository manifest entry %s contains whitespace in an identifier", key)
		}
		if r.Upstream != "" {
			parts := strings.Split(r.Upstream, "/")
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(r.Upstream, "\r\n\t ") {
				return nil, fmt.Errorf("invalid upstream repository %q in %s; expected owner/name", r.Upstream, key)
			}
		}
		for _, pattern := range append(append([]string{}, r.Include...), r.Exclude...) {
			if strings.TrimSpace(pattern) == "" {
				return nil, fmt.Errorf("empty glob in %s", key)
			}
			if _, err := pathpkg.Match(pattern, "sample/path"); err != nil {
				return nil, fmt.Errorf("invalid glob %q in %s: %w", pattern, key, err)
			}
		}
		outputSeen := map[string]bool{}
		for _, output := range r.Outputs {
			if strings.TrimSpace(output) == "" || outputSeen[output] {
				return nil, fmt.Errorf("empty or duplicate output %q in %s", output, key)
			}
			outputSeen[output] = true
		}
	}
	return manifest.Repos, nil
}
