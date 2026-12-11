package apidocs

import (
	"bytes"
	"encoding/json"
)

// example builds JSON for a schema from the examples of its properties.
func (s *Spec) example(out *bytes.Buffer, schema *Schema) error {
	if len(schema.Examples) > 0 {
		return writeNode(out, &schema.Examples[0])
	}
	if resolved := s.resolve(schema); resolved != schema {
		return s.example(out, resolved)
	}
	if len(schema.OneOf) > 0 {
		return s.example(out, schema.OneOf[0])
	}
	if schema.Items != nil {
		out.WriteByte('[')
		if err := s.example(out, schema.Items); err != nil {
			return err
		}
		out.WriteByte(']')
		return nil
	}
	if len(schema.Properties) == 0 {
		out.WriteString("{}")
		return nil
	}
	out.WriteByte('{')
	for i, property := range schema.Properties {
		if i > 0 {
			out.WriteByte(',')
		}
		writeJSONString(out, property.Key)
		out.WriteByte(':')
		if err := s.example(out, property.Value); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

type namedText struct {
	Name string
	Text string
}

// mediaExamples lists the examples of a request or response body as text.
func (s *Spec) mediaExamples(contentType string, media *MediaType) ([]namedText, error) {
	if len(media.Examples) > 0 {
		var examples []namedText
		for _, named := range media.Examples {
			var out bytes.Buffer
			if err := writeNode(&out, &named.Value.Value); err != nil {
				return nil, err
			}
			examples = append(examples, namedText{named.Key, indentJSON(out.Bytes())})
		}
		return examples, nil
	}
	if contentType != "application/json" {
		return []namedText{{Text: media.Example.Value}}, nil
	}
	var out bytes.Buffer
	if media.Example.Kind != 0 {
		if err := writeNode(&out, &media.Example); err != nil {
			return nil, err
		}
	} else if err := s.example(&out, media.Schema); err != nil {
		return nil, err
	}
	return []namedText{{Text: indentJSON(out.Bytes())}}, nil
}

func indentJSON(compact []byte) string {
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return string(compact)
	}
	return out.String()
}
