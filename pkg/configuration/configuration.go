// Package configuration provides a tag-based configuration loader from environment variables
// with support for defaults, required fields, nested structs, and auto-reload.
package configuration

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

// Config holds configurator settings.
type Config struct {
	Environment        string
	ENVPrefix          string
	logger             *zap.Logger
	Debug              bool
	AutoReload         bool
	AutoReloadInterval time.Duration
	AutoReloadCallback func(config interface{})

	// ErrorOnUnmatchedKeys controls whether unmatched YAML keys cause an error.
	ErrorOnUnmatchedKeys bool
}

// Configurator loads configuration from environment variables and defaults using struct tags.
type Configurator struct {
	*Config
}

// New initializes a Configurator.
func New(config *Config) *Configurator {
	if config == nil {
		config = &Config{}
	}

	if config.AutoReload && config.AutoReloadInterval == 0 {
		config.AutoReloadInterval = time.Second
	}

	if config.logger == nil {
		config.logger = zap.NewNop()
	}

	return &Configurator{Config: config}
}

// Load processes defaults and environment variables into the config struct.
func (c *Configurator) Load(config interface{}) error {
	if err := c.processDefaults(config); err != nil {
		return fmt.Errorf("process defaults config error: %w", err)
	}

	if err := c.processTags(config); err != nil {
		return fmt.Errorf("process tags error: %w", err)
	}

	return nil
}

func (c *Configurator) processDefaults(config interface{}) error { //nolint:gocognit
	configValue := reflect.Indirect(reflect.ValueOf(config))

	if configValue.Kind() != reflect.Struct {
		return errors.New("invalid config, should be struct")
	}

	configType := configValue.Type()
	for i := 0; i < configType.NumField(); i++ {
		var (
			fieldStruct = configType.Field(i)
			field       = configValue.Field(i)
		)

		if !field.CanAddr() || !field.CanInterface() {
			continue
		}

		if isBlank := reflect.DeepEqual(field.Interface(), reflect.Zero(field.Type()).Interface()); isBlank {
			if value := fieldStruct.Tag.Get("default"); value != "" {
				if err := yaml.Unmarshal([]byte(value), field.Addr().Interface()); err != nil {
					return err
				}
			}
		}

		for field.Kind() == reflect.Pointer {
			field = field.Elem()
		}

		switch field.Kind() { //nolint:exhaustive
		case reflect.Struct:
			if err := c.processDefaults(field.Addr().Interface()); err != nil {
				return err
			}
		case reflect.Slice:
			for i := 0; i < field.Len(); i++ {
				if reflect.Indirect(field.Index(i)).Kind() == reflect.Struct {
					if err := c.processDefaults(field.Index(i).Addr().Interface()); err != nil {
						return err
					}
				}
			}
		default:
		}
	}

	return nil
}

func (c *Configurator) processTags(config interface{}, prefixes ...string) error { //nolint:gocognit
	configValue := reflect.Indirect(reflect.ValueOf(config))
	if configValue.Kind() != reflect.Struct {
		return errors.New("invalid config, should be struct")
	}

	configType := configValue.Type()
	for i := 0; i < configType.NumField(); i++ {
		var (
			envNames    []string
			fieldStruct = configType.Field(i)
			field       = configValue.Field(i)
			envName     = fieldStruct.Tag.Get("env")
		)

		if !field.CanAddr() || !field.CanInterface() {
			continue
		}

		if envName == "" {
			joinedName := strings.Join(append(prefixes, fieldStruct.Name), "_")
			envNames = append(envNames, joinedName, strings.ToUpper(joinedName))
		} else {
			envNames = []string{envName}
		}

		c.logger.Debug("trying to load field from env",
			zap.String("struct", configType.Name()),
			zap.String("field", fieldStruct.Name),
			zap.Strings("envs", envNames),
		)

		for _, env := range envNames {
			if value := os.Getenv(env); value != "" {
				c.logger.Debug("loaded configuration from env",
					zap.String("struct", configType.Name()),
					zap.String("field", fieldStruct.Name),
					zap.String("env", env),
				)

				switch reflect.Indirect(field).Kind() { //nolint:exhaustive
				case reflect.Bool:
					switch strings.ToLower(value) {
					case "", "0", "f", "false":
						field.Set(reflect.ValueOf(false))
					default:
						field.Set(reflect.ValueOf(true))
					}
				case reflect.String:
					field.Set(reflect.ValueOf(value))
				default:
					if err := yaml.Unmarshal([]byte(value), field.Addr().Interface()); err != nil {
						return err
					}
				}

				break
			}
		}

		if isBlank := reflect.DeepEqual(field.Interface(), reflect.Zero(field.Type()).Interface()); isBlank && fieldStruct.Tag.Get("required") == "true" {
			return errors.New(fieldStruct.Name + " is required, but blank")
		}

		for field.Kind() == reflect.Pointer {
			field = field.Elem()
		}

		if field.Kind() == reflect.Struct {
			if err := c.processTags(field.Addr().Interface(), getPrefixForStruct(prefixes, &fieldStruct)...); err != nil {
				return err
			}
		}

		if field.Kind() == reflect.Slice {
			if arrLen := field.Len(); arrLen > 0 {
				for i := 0; i < arrLen; i++ {
					if reflect.Indirect(field.Index(i)).Kind() == reflect.Struct {
						if err := c.processTags(field.Index(i).Addr().Interface(), append(getPrefixForStruct(prefixes, &fieldStruct), fmt.Sprint(i))...); err != nil {
							return err
						}
					}
				}
			} else {
				defer func(field reflect.Value, fieldStruct reflect.StructField) {
					if !configValue.IsZero() {
						newVal := reflect.New(field.Type().Elem()).Elem()
						if newVal.Kind() == reflect.Struct {
							idx := 0

							for {
								newVal = reflect.New(field.Type().Elem()).Elem()
								if err := c.processTags(newVal.Addr().Interface(), append(getPrefixForStruct(prefixes, &fieldStruct), fmt.Sprint(idx))...); err != nil {
									return
								} else if reflect.DeepEqual(newVal.Interface(), reflect.New(field.Type().Elem()).Elem().Interface()) {
									break
								}

								idx++
								field.Set(reflect.Append(field, newVal))
							}
						}
					}
				}(field, fieldStruct)
			}
		}
	}

	return nil
}

func getPrefixForStruct(prefixes []string, fieldStruct *reflect.StructField) []string {
	if fieldStruct.Anonymous && fieldStruct.Tag.Get("anonymous") == "true" {
		return prefixes
	}

	return append(prefixes, fieldStruct.Name)
}
