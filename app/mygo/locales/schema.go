package locales

import (
	"github.com/egoist/mygo/i18n"

	"github.com/getkiko/kiko/app/mygo/pkg/schema"
)

// Package schema (app/mygo/pkg/schema) keeps its tables' texts in
// Simplified Chinese and its messages in English; the catalogs say both
// in the language the app shows. Its message keys are the catalogs'.
func init() { schema.SetLocalizer(schemaLocalizer{}) }

type schemaLocalizer struct{}

func (schemaLocalizer) Locale() string          { return i18n.Locale() }
func (schemaLocalizer) Text(text string) string { return T(text) }

func (schemaLocalizer) Message(key string, args map[string]any) string {
	return Catalog.Format(i18n.Locale(), key, args)
}
