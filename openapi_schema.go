package documents

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

// The request bodies in the OpenAPI document come from the Go types the handlers read,
// so the document and the code can't drift apart. A field's json tag names it, its Go
// type gives the schema type, and an enum tag lists the values the handler takes.

// schemaDepth stops a type that holds itself (a question's row questions) from
// describing itself forever.
var schemaDepth = one + one + one

var (
	rawMessageType = reflect.TypeOf(json.RawMessage{})
	timeType       = reflect.TypeOf(time.Time{})
)

// bodySchema is the JSON schema of the body type in, with the fields named in required
// marked required.
func bodySchema(in any, required []string) map[string]any {
	s := schemaOf(reflect.TypeOf(in), zero)
	if len(required) > zero {
		s["required"] = required
	}
	return s
}

func schemaOf(t reflect.Type, depth int) map[string]any {
	if t == rawMessageType {
		return map[string]any{}
	}
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return schemaOf(t.Elem(), depth)
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem(), depth)}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaOf(t.Elem(), depth)}
	case reflect.Struct:
		if depth >= schemaDepth {
			return map[string]any{"type": "object"}
		}
		props := map[string]any{}
		addFields(props, t, depth)
		return map[string]any{"type": "object", "properties": props}
	}
	return map[string]any{}
}

// addFields adds t's JSON fields to props, the fields of embedded structs included.
func addFields(props map[string]any, t reflect.Type, depth int) {
	for i := zero; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag.Get("json") == "" {
			addFields(props, f.Type, depth)
			continue
		}
		if !f.IsExported() {
			continue
		}
		name := strings.Split(f.Tag.Get("json"), ",")[zero]
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		s := schemaOf(f.Type, depth+one)
		if e := f.Tag.Get("enum"); e != "" {
			s["enum"] = strings.Split(e, ",")
		}
		props[name] = s
	}
}

// requestBody is the body a POST, PUT or PATCH endpoint takes: a JSON object, or the
// same fields as a form post. An upload takes a multipart form with the file in "file".
func requestBody(rt route) map[string]any {
	var s map[string]any
	if rt.In != nil {
		s = bodySchema(rt.In, rt.Require)
	} else {
		s = map[string]any{"type": "object"}
	}
	content := map[string]any{
		"application/json":                  map[string]any{"schema": s},
		"application/x-www-form-urlencoded": map[string]any{"schema": s},
	}
	if rt.Upload {
		props := map[string]any{"file": map[string]string{"type": "string", "format": "binary"}}
		if p, ok := s["properties"].(map[string]any); ok {
			for k, v := range p {
				props[k] = v
			}
		}
		content["multipart/form-data"] = map[string]any{"schema": map[string]any{"type": "object", "properties": props}}
	}
	return map[string]any{"required": len(rt.Require) > zero, "content": content}
}
