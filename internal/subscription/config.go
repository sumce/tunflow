package subscription

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// normalizeValue turns YAML and JSON decoding results into a small,
// deterministic set of JSON-compatible values. Map keys must be strings so a
// node can be stored as JSON and generated into YAML without surprises.
func normalizeValue(value any) (any, error) {
	switch v := value.(type) {
	case nil, bool, string:
		return v, nil
	case int:
		return int64(v), nil
	case int8:
		return int64(v), nil
	case int16:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case int64:
		return v, nil
	case uint:
		return int64(v), nil
	case uint8:
		return int64(v), nil
	case uint16:
		return int64(v), nil
	case uint32:
		return int64(v), nil
	case uint64:
		if v > math.MaxInt64 {
			return nil, fmt.Errorf("integer is too large")
		}
		return int64(v), nil
	case float32:
		return normalizeFloat(float64(v)), nil
	case float64:
		return normalizeFloat(v), nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, nil
		}
		f, err := v.Float64()
		if err != nil {
			return nil, fmt.Errorf("invalid number")
		}
		return normalizeFloat(f), nil
	case time.Time:
		return v.UTC().Format(time.RFC3339), nil
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			normalized, err := normalizeValue(item)
			if err != nil {
				return nil, err
			}
			result[i] = normalized
		}
		return result, nil
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			normalized, err := normalizeValue(item)
			if err != nil {
				return nil, err
			}
			result[key] = normalized
		}
		return result, nil
	case map[any]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("map keys must be strings")
			}
			normalized, err := normalizeValue(item)
			if err != nil {
				return nil, err
			}
			result[name] = normalized
		}
		return result, nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", value)
	}
}

func normalizeFloat(value float64) any {
	if value == math.Trunc(value) && value >= math.MinInt64 && value <= math.MaxInt64 {
		return int64(value)
	}
	return value
}

func normalizeMap(value any) (map[string]any, error) {
	normalized, err := normalizeValue(value)
	if err != nil {
		return nil, err
	}
	result, ok := normalized.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("value must be an object")
	}
	return result, nil
}

// fingerprintNode intentionally excludes the display name: two subscription
// sources usually rename the same proxy. Everything else is part of the node
// identity and must match before the entries are deduplicated.
func fingerprintNode(config map[string]any) (string, error) {
	withoutName := make(map[string]any, len(config))
	for key, value := range config {
		if key != "name" {
			withoutName[key] = value
		}
	}
	encoded, err := json.Marshal(withoutName)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func encodeNodeConfig(config map[string]any) (string, error) {
	encoded, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	if len(encoded) > maxNodeConfigBytes {
		return "", invalid("node configuration is too large")
	}
	return string(encoded), nil
}

func decodeNodeConfig(raw string) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	config, err := normalizeMap(value)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxNodeConfigBytes {
		return nil, invalid("node configuration is too large")
	}
	return config, nil
}

func validateNoChain(config map[string]any) error {
	if _, exists := config["dialer-proxy"]; exists {
		return invalid("chained proxy nodes are not supported yet")
	}
	return nil
}

func nodeMetadata(config map[string]any) (string, string, string, int, error) {
	name, err := stringField(config, "name")
	if err != nil {
		return "", "", "", 0, err
	}
	nodeType, err := stringField(config, "type")
	if err != nil {
		return "", "", "", 0, err
	}
	server, err := stringField(config, "server")
	if err != nil {
		return "", "", "", 0, err
	}
	port, err := intField(config, "port")
	if err != nil {
		return "", "", "", 0, err
	}
	name, err = validateNodeName(name)
	if err != nil {
		return "", "", "", 0, err
	}
	nodeType, err = validateNodeType(nodeType)
	if err != nil {
		return "", "", "", 0, err
	}
	server, err = validateNodeServer(server)
	if err != nil {
		return "", "", "", 0, err
	}
	if err := validatePort(port); err != nil {
		return "", "", "", 0, err
	}
	return name, nodeType, server, port, nil
}

func stringField(config map[string]any, key string) (string, error) {
	value, ok := config[key]
	if !ok {
		return "", invalid("node is missing %s", key)
	}
	text, ok := value.(string)
	if !ok {
		return "", invalid("node %s must be a string", key)
	}
	return text, nil
}

func intField(config map[string]any, key string) (int, error) {
	value, ok := config[key]
	if !ok {
		return 0, invalid("node is missing %s", key)
	}
	switch number := value.(type) {
	case int64:
		return int(number), nil
	case int:
		return number, nil
	case float64:
		if number == math.Trunc(number) {
			return int(number), nil
		}
	case string:
		trimmed := strings.TrimSpace(number)
		var port int
		if _, err := fmt.Sscanf(trimmed, "%d", &port); err == nil && fmt.Sprintf("%d", port) == trimmed {
			return port, nil
		}
	}
	return 0, invalid("node %s must be an integer", key)
}

func buildProxyConfig(name, nodeType, server string, port int, extra map[string]any) (map[string]any, error) {
	config := make(map[string]any, len(extra)+4)
	for key, value := range extra {
		switch key {
		case "name", "type", "server", "port":
			return nil, invalid("node config must not override %s", key)
		}
		normalized, err := normalizeValue(value)
		if err != nil {
			return nil, invalid("node config contains an unsupported value")
		}
		config[key] = normalized
	}
	if err := validateNoChain(config); err != nil {
		return nil, err
	}
	config["name"] = name
	config["type"] = nodeType
	config["server"] = server
	config["port"] = int64(port)
	return config, nil
}

func sourceKey(kind, subscriptionID, originName string) string {
	encoded, _ := json.Marshal([]string{kind, subscriptionID, originName})
	return string(encoded)
}
