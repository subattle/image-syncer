package types

import (
	"fmt"
	"os"

	"github.com/AliyunContainerService/image-syncer/pkg/utils"
)

type ImageList map[string][]string

// ImageRule describes the destinations and optional per-image manifest filter for a source image.
type ImageRule struct {
	Destinations []string
	Filter       ManifestFilter
}

func parseStringOrSlice(raw interface{}, fieldName, source string, expandEnv, allowEmpty bool) ([]string, error) {
	switch v := raw.(type) {
	case string:
		if len(v) == 0 {
			if allowEmpty {
				return nil, nil
			}
			return nil, fmt.Errorf("empty %s is not supported for source: %v", fieldName, source)
		}
		if expandEnv {
			v = os.ExpandEnv(v)
		}
		return []string{v}, nil
	case []interface{}:
		if len(v) == 0 {
			if allowEmpty {
				return nil, nil
			}
			return nil, fmt.Errorf("empty %s is not supported for source: %v", fieldName, source)
		}
		result := make([]string, 0, len(v))
		for _, item := range v {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("invalid %s %v for source %q: elements must be strings", fieldName, raw, source)
			}
			if len(str) == 0 {
				return nil, fmt.Errorf("empty %s is not supported for source: %v", fieldName, source)
			}
			if expandEnv {
				str = os.ExpandEnv(str)
			}
			result = append(result, str)
		}
		return utils.RemoveDuplicateItems(result), nil
	default:
		return nil, fmt.Errorf("invalid %s %v for source %q: expected string or []string", fieldName, raw, source)
	}
}

func normalizeObjectMap(raw interface{}, source string) (map[string]interface{}, bool, error) {
	switch m := raw.(type) {
	case map[string]interface{}:
		return m, true, nil
	case map[interface{}]interface{}:
		normalized := make(map[string]interface{}, len(m))
		for k, v := range m {
			ks, ok := k.(string)
			if !ok {
				return nil, true, fmt.Errorf("invalid config key %v for source %q: key must be string", k, source)
			}
			normalized[ks] = v
		}
		return normalized, true, nil
	default:
		return nil, false, nil
	}
}

// NewImageRules parses image sync rules, supporting string, []string, and structured object forms.
func NewImageRules(origin map[string]interface{}) (map[string]ImageRule, error) {
	result := make(map[string]ImageRule, len(origin))

	for source, dest := range origin {
		objMap, isObj, err := normalizeObjectMap(dest, source)
		if err != nil {
			return nil, err
		}

		if !isObj {
			dests, err := parseStringOrSlice(dest, "destination", source, true, false)
			if err != nil {
				return nil, err
			}
			result[source] = ImageRule{Destinations: dests}
			continue
		}

		var rule ImageRule
		var destSet bool

		for k, v := range objMap {
			switch k {
			case "dest", "destination":
				if destSet {
					return nil, fmt.Errorf("both \"dest\" and \"destination\" specified for source %q", source)
				}
				dests, err := parseStringOrSlice(v, k, source, true, false)
				if err != nil {
					return nil, err
				}
				rule.Destinations = dests
				destSet = true
			case "platforms":
				platforms, err := parseStringOrSlice(v, "platforms", source, false, true)
				if err != nil {
					return nil, err
				}
				rule.Filter.Platforms = utils.RemoveEmptyItems(platforms)
			case "os":
				osList, err := parseStringOrSlice(v, "os", source, false, true)
				if err != nil {
					return nil, err
				}
				rule.Filter.OS = utils.RemoveEmptyItems(osList)
			case "arch":
				archList, err := parseStringOrSlice(v, "arch", source, false, true)
				if err != nil {
					return nil, err
				}
				rule.Filter.Arch = utils.RemoveEmptyItems(archList)
			case "skip_unknown":
				b, ok := v.(bool)
				if !ok {
					return nil, fmt.Errorf("invalid skip_unknown %v for source %q: expected bool", v, source)
				}
				rule.Filter.SkipUnknown = &b
			default:
				return nil, fmt.Errorf("unknown field %q in image rule for source %q", k, source)
			}
		}

		if len(rule.Destinations) == 0 {
			return nil, fmt.Errorf("missing destination (\"dest\") for source %q", source)
		}
		if err := rule.Filter.Validate(); err != nil {
			return nil, fmt.Errorf("invalid manifest filter for source %q: %v", source, err)
		}

		result[source] = rule
	}

	return result, nil
}

func NewImageList(origin map[string]interface{}) (ImageList, error) {
	result := map[string][]string{}

	for source, dest := range origin {
		convertErr := fmt.Errorf("invalid destination %v for source \"%v\", "+
			"destination should only be string or []string", dest, source)

		emptyDestErr := fmt.Errorf("empty destination is not supported for source: %v", source)

		if destList, ok := dest.([]interface{}); ok {
			// check if is destination is a []string
			for _, d := range destList {
				destStr, ok := d.(string)
				if !ok {
					return nil, convertErr
				}

				if len(destStr) == 0 {
					return nil, emptyDestErr
				}
				result[source] = append(result[source], os.ExpandEnv(destStr))
			}

			// empty slice is the same with an empty string
			if len(destList) == 0 {
				return nil, emptyDestErr
			}

			result[source] = utils.RemoveDuplicateItems(result[source])
		} else if destStr, ok := dest.(string); ok {
			// check if is destination is a string
			if len(destStr) == 0 {
				return nil, emptyDestErr
			}
			result[source] = append(result[source], os.ExpandEnv(destStr))
		} else {
			return nil, convertErr
		}
	}

	return result, nil
}

func (i ImageList) Query(src, dst string) bool {
	destList, exist := i[src]
	if exist {
		// check if is destination is a []string
		for _, d := range destList {
			if d == dst {
				return true
			}
		}
	}

	return false
}

func (i ImageList) Add(src, dst string) {
	if exist := i.Query(src, dst); !exist {
		i[src] = append(i[src], dst)
	}
}
