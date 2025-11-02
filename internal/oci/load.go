package oci

import (
	"bytes"
	"canner/internal/log"
	"encoding/json"
	"os"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
)

func ociLog() *zap.Logger {
	return log.With(zap.String("package", "oci"))
}

// LoadSpec читает config.json и загружает его содержимое в структуру specs.Spec
func LoadSpec(cfgPath string) (*specs.Spec, error) {
	ociLog().Debug("reading config.json...", zap.String("path", cfgPath))

	b, err := os.ReadFile(cfgPath)
	if err != nil {
		ociLog().Debug("read failed", zap.Error(err))
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()

	var spec specs.Spec
	if err = dec.Decode(&spec); err != nil {
		ociLog().Debug("json decode failed", zap.Error(err))
		return nil, err
	}

	ociLog().Debug("config loaded",
		zap.Int("mount count", len(spec.Mounts)),
		zap.Int("args count", len(spec.Process.Args)),
	)
	return &spec, nil
}
