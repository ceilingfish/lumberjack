package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const ConfigFileName = ".lumberjack.yml"

var ErrInvalid = errors.New("invalid setup config")

var errStepsReplaced = errors.New("`steps` is no longer supported; replace it with a `setup` command:\n\n" +
	"setup: |\n  mise install --yes\n\n" +
	"or with separate `local` and `remote` commands under `setup`")

type Kind string

const (
	Local  Kind = "local"
	Remote Kind = "remote"
)

func (k Kind) Other() Kind {
	if k == Local {
		return Remote
	}
	return Local
}

type Config struct {
	Local  string
	Remote string
}

func (c Config) Command(kind Kind) string {
	if kind == Remote {
		return c.Remote
	}
	return c.Local
}

func Parse(data []byte) (Config, error) {
	cfg, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return cfg, nil
}

func parse(data []byte) (Config, error) {
	var doc map[string]yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Config{}, err
	}
	if _, ok := doc["steps"]; ok {
		return Config{}, errStepsReplaced
	}
	node, ok := doc["setup"]
	if !ok {
		return Config{}, nil
	}
	switch node.ShortTag() {
	case "!!str":
		command, err := parseCommand("setup", node)
		return Config{Local: command, Remote: command}, err
	case "!!map":
		return parseKinds(node)
	default:
		return Config{}, errors.New("`setup` must be a command or a mapping of `local` and `remote` commands")
	}
}

func parseKinds(node yaml.Node) (Config, error) {
	var commands map[string]yaml.Node
	if err := node.Decode(&commands); err != nil {
		return Config{}, err
	}
	var cfg Config
	for key, value := range commands {
		command, err := parseCommand("setup."+key, value)
		switch Kind(key) {
		case Local:
			cfg.Local = command
		case Remote:
			cfg.Remote = command
		default:
			return Config{}, fmt.Errorf("unknown key `setup.%s`; only `local` and `remote` are supported", key)
		}
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func parseCommand(key string, node yaml.Node) (string, error) {
	if node.ShortTag() != "!!str" {
		return "", fmt.Errorf("`%s` must be a command string", key)
	}
	var command string
	if err := node.Decode(&command); err != nil {
		return "", err
	}
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("`%s` must not be empty", key)
	}
	return strings.TrimRight(command, "\n"), nil
}

func Fingerprint(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
