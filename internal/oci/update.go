package oci

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
)

// UpdateProcessArgs меняет Process.Args в конфиге по пути cfgPath
func UpdateProcessArgs(cfgPath string, newArgs []string) error {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		ociLog().Warn("faield to read config", zap.String("path", cfgPath), zap.Error(err))
		return fmt.Errorf("failed to read %s: %w", cfgPath, err)
	}

	var spec specs.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		ociLog().Warn("failed to decode config", zap.Error(err))
		return fmt.Errorf("failed to decode config: %w", err)
	}

	spec.Process.Args = newArgs
	out, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		ociLog().Warn("failed to encode config: %w", zap.Error(err))
		return fmt.Errorf("failed to encode config: %w", err)
	}

	if err := os.WriteFile(cfgPath, out, 0o644); err != nil {
		ociLog().Warn("failed to write config", zap.Error(err))
		return fmt.Errorf("failed to write config: %w", err)
	}

	return nil
}
