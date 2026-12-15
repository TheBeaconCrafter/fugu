package target

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Factory creates targets of one type from their JSON config and secret.
type Factory struct {
	// Normalize decodes, validates and re-encodes a config, dropping unknown fields.
	Normalize func(config json.RawMessage) (json.RawMessage, error)
	// Create builds the target. secret is the decrypted secret (e.g. a password), may be empty.
	Create func(config json.RawMessage, secret string) (Target, error)
	// UsesSecret reports whether the type has a secret at all.
	UsesSecret bool
}

// Types holds every supported target type. Register new types (S3, SFTP, ...) here.
var Types = map[string]Factory{
	TypeLocal: {
		Normalize: normalize[LocalConfig](func(c LocalConfig) error { return c.Validate() }),
		Create: func(config json.RawMessage, _ string) (Target, error) {
			var c LocalConfig
			if err := decodeStrict(config, &c); err != nil {
				return nil, err
			}
			return NewLocal(c)
		},
	},
	TypeWebDAV: {
		Normalize: normalize[WebDAVConfig](func(c WebDAVConfig) error { return c.Validate() }),
		Create: func(config json.RawMessage, secret string) (Target, error) {
			var c WebDAVConfig
			if err := decodeStrict(config, &c); err != nil {
				return nil, err
			}
			c.Password = secret
			return NewWebDAV(c)
		},
		UsesSecret: true,
	},
}

// New creates a target of the given type.
func New(typ string, config json.RawMessage, secret string) (Target, error) {
	f, ok := Types[typ]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
	}
	return f.Create(config, secret)
}

// Normalize validates a config for the given type and returns it in canonical form.
func Normalize(typ string, config json.RawMessage) (json.RawMessage, error) {
	f, ok := Types[typ]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownType, typ)
	}
	return f.Normalize(config)
}

func decodeStrict(data json.RawMessage, v interface{}) error {
	if len(bytes.TrimSpace(data)) == 0 {
		data = json.RawMessage("{}")
	}
	return json.Unmarshal(data, v)
}

func normalize[T any](validate func(T) error) func(json.RawMessage) (json.RawMessage, error) {
	return func(config json.RawMessage) (json.RawMessage, error) {
		var c T
		if err := decodeStrict(config, &c); err != nil {
			return nil, err
		}
		if err := validate(c); err != nil {
			return nil, err
		}
		return json.Marshal(c)
	}
}
