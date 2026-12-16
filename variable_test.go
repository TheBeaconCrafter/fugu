package pufferpanel_test

import (
	"encoding/json"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/spf13/cast"
	"github.com/stretchr/testify/assert"
)

func TestVariable_SetValue(t *testing.T) {
	tests := []struct {
		name        string
		valType     string
		options     []any
		val         any
		overrideVal any
		wantErr     bool
	}{
		{
			valType: "string",
			val:     "",
		},
		{
			valType: "string",
			val:     "test",
		},
		{
			valType:     "string",
			val:         123,
			overrideVal: "123",
		},
		{
			valType:     "string",
			val:         false,
			overrideVal: "false",
		},
		{
			valType: "string",
			val:     "12345",
		},
		{
			valType: "integer",
			val:     "bad data",
			wantErr: true,
		},
		{
			valType:     "integer",
			val:         "",
			overrideVal: 0,
		},
		{
			valType: "integer",
			val:     0,
		},
		{
			valType: "integer",
			val:     1,
		},
		{
			valType: "integer",
			val:     -1,
		},
		{
			valType: "integer",
			val:     60030201201,
		},
		{
			valType: "integer",
			val:     0,
		},
		{
			valType:     "boolean",
			val:         0,
			overrideVal: false,
		},
		{
			valType:     "boolean",
			val:         1,
			overrideVal: true,
		},
		{
			valType:     "boolean",
			val:         "0",
			overrideVal: false,
		},
		{
			valType:     "boolean",
			val:         "1",
			overrideVal: true,
		},
		{
			valType:     "boolean",
			val:         "false",
			overrideVal: false,
		},
		{
			valType:     "boolean",
			val:         "true",
			overrideVal: true,
		},
		{
			valType: "boolean",
			val:     false,
		},
		{
			valType: "boolean",
			val:     true,
		},
		{
			valType: "boolean",
			val:     "invalid",
			wantErr: true,
		},
		{
			valType: "badtype",
			wantErr: true,
		},
		{
			valType: "option",
			options: []any{
				"one", "two", "three",
			},
			val: "one",
		},
		{
			valType: "option",
			options: []any{
				"one", "two", "three",
			},
			val: "two",
		},
		{
			valType: "option",
			options: []any{
				1, 2, 3,
			},
			val: 2,
		},
		{
			valType: "option",
			options: []any{
				"one", "two", "three",
			},
			val:     "four",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.valType+"_"+cast.ToString(tt.val), func(t *testing.T) {
			v := &pufferpanel.Variable{
				Type: pufferpanel.Type{
					Type: tt.valType,
				},
				Value: "START_VALUE",
			}
			if len(tt.options) > 0 {
				for _, o := range tt.options {
					v.Options = append(v.Options, pufferpanel.VariableOption{Value: o})
				}
			}
			gotErr := v.SetValue(tt.val)
			if tt.wantErr {
				assert.Error(t, gotErr)
				assert.Equal(t, v.Value, "START_VALUE")
				return
			} else if !assert.NoError(t, gotErr) {
				return
			}

			if tt.overrideVal == nil {
				assert.Equal(t, tt.val, v.Value)
			} else {
				assert.Equal(t, tt.overrideVal, v.Value)
			}
		})
	}
}

func TestVariable_UnmarshalJSON_Option(t *testing.T) {
	const opts = `"options": [{"value": "survival"}, {"value": "endless"}]`
	tests := []struct {
		name    string
		json    string
		want    any
		wantErr string
	}{
		{name: "valid", json: `{"type": "option", "value": "endless", ` + opts + `}`, want: "endless"},
		//templates and servers saved before option values were enforced
		{name: "empty", json: `{"type": "option", "value": "", ` + opts + `}`, want: ""},
		{name: "null", json: `{"type": "option", "value": null, ` + opts + `}`, want: ""},
		{name: "missing", json: `{"type": "option", ` + opts + `}`, want: ""},
		{name: "unknown", json: `{"type": "option", "value": "hardcore", ` + opts + `}`, wantErr: "unknown value hardcore (options: survival, endless)"},
		{name: "numeric", json: `{"type": "option", "value": 2, "options": [{"value": 1}, {"value": 2}]}`, want: float64(2)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v pufferpanel.Variable
			err := json.Unmarshal([]byte(tt.json), &v)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, v.Value)
		})
	}
}

func TestServer_UnmarshalWithUnsetOption(t *testing.T) {
	var s pufferpanel.Server
	err := json.Unmarshal([]byte(`{"type": "dontstarvetogether", "display": "Don't Starve Together", "data": {
		"gamemode": {"type": "option", "value": "", "options": [{"value": "survival"}, {"value": "endless"}]},
		"port": {"type": "integer", "value": 10999}
	}}`), &s)
	assert.NoError(t, err)
	assert.Equal(t, "", s.Variables["gamemode"].Value)
	assert.Equal(t, 10999, s.Variables["port"].Value)
}
