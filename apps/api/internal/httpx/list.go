package httpx

import (
	"net/http"
	"reflect"
)

// listData makes a nil slice, or nil, encode as [] instead of null.
func listData(data any) any {
	if data == nil {
		return []any{}
	}
	if v := reflect.ValueOf(data); v.Kind() == reflect.Slice && v.IsNil() {
		return []any{}
	}
	return data
}

// WriteList writes a page-mode list: {"data":[...],"total":n}.
func WriteList(w http.ResponseWriter, data any, total int) {
	WriteJSON(w, http.StatusOK, struct {
		Data  any `json:"data"`
		Total int `json:"total"`
	}{listData(data), total})
}

// WriteCursorList writes a cursor-mode list: {"data":[...],"next_cursor":"..."}.
// An empty next writes null: there is no next page.
func WriteCursorList(w http.ResponseWriter, data any, next string) {
	var cursor *string
	if next != "" {
		cursor = &next
	}
	WriteJSON(w, http.StatusOK, struct {
		Data       any     `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}{listData(data), cursor})
}

// WriteMany writes a getMany response: {"data":[...]}.
func WriteMany(w http.ResponseWriter, data any) {
	WriteJSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{listData(data)})
}
