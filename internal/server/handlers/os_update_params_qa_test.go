package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer. PATCH-DASH-001 slice 7: JSON edge cases of the closed
// os_update parameters (AC-068, C11, C21, SEC-008, SEC-019).

// Covers AC-068. Whatever spelling the JSON uses, the server judges the key the
// decoder produced, so an escaped key is the same key.
func TestSendCommand_PD_AC068_QA_EscapedAndDuplicateKeys(t *testing.T) {
	refused := map[string]string{
		"escaped capital Mode":               `{"action":"os_update","params":{"Mode":"security"}}`,
		"escaped unknown key":                `{"action":"os_update","params":{"mode":"full","force":true}}`,
		"escaped top-level mode":             `{"action":"os_update","mode":"security"}`,
		"escaped top-level capital Params":   `{"action":"os_update","Params":{"mode":"repair"}}`,
		"duplicate mode, last one unknown":   `{"action":"os_update","params":{"mode":"full","mode":"nonsense"}}`,
		"duplicate params, second has typo":  `{"action":"os_update","params":{"mode":"full"},"params":{"moed":"repair"}}`,
		"duplicate params, first has typo":   `{"action":"os_update","params":{"moed":"repair"},"params":{"mode":"full"}}`,
		"nested object as mode":              `{"action":"os_update","params":{"mode":{"mode":"full"}}}`,
		"array as mode":                      `{"action":"os_update","params":{"mode":["full"]}}`,
		"float as mode":                      `{"action":"os_update","params":{"mode":1.5e3}}`,
		"zero as mode":                       `{"action":"os_update","params":{"mode":0}}`,
		"mode with trailing space":           `{"action":"os_update","params":{"mode":"full "}}`,
		"mode with capital value":            `{"action":"os_update","params":{"mode":"Full"}}`,
		"mode with null byte":                `{"action":"os_update","params":{"mode":"full\u0000"}}`,
		"mode with unicode look-alike":       `{"action":"os_update","params":{"mode":"full​"}}`,
		"mode with a sql payload":            `{"action":"os_update","params":{"mode":"full'; DROP TABLE commands;--"}}`,
		"key with a sql payload":             `{"action":"os_update","params":{"mode":"full","a'; DROP TABLE commands;--":1}}`,
		"params is an array":                 `{"action":"os_update","params":[]}`,
		"params is a string":                 `{"action":"os_update","params":"mode"}`,
		"top-level key with different case":  `{"action":"os_update","params":{"mode":"full"},"Confirm_Host":"x"}`,
		"reboot variant beside valid mode":   `{"action":"os_update","params":{"mode":"full","Reboot_If_Required":true}}`,
		"empty key":                          `{"action":"os_update","params":{"":"full"}}`,
		"unknown key whose value is null":    `{"action":"os_update","params":{"mode":"full","x":null}}`,
		"long unknown key":                   `{"action":"os_update","params":{"` + strings.Repeat("k", 60000) + `":1}}`,
		"long mode value":                    `{"action":"os_update","params":{"mode":"` + strings.Repeat("f", 60000) + `"}}`,
		"second object after the body":       `{"action":"os_update","params":{"mode":"full"}} {"params":{"mode":"repair"}}`,
		"text after the body":                `{"action":"os_update","params":{"mode":"full"}}x`,
		"body over the 128 KiB cap":          `{"action":"os_update","params":{"mode":"full","x":"` + strings.Repeat("a", 140000) + `"}}`,
		"capital Action with unknown params": `{"ACTION":"os_update","params":{"mode":"nonsense"}}`,
	}
	for name, body := range refused {
		t.Run("[AC-068] refused: "+name, func(t *testing.T) {
			h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

			rec := postCommand(t, h, body)

			assert.Equal(t, http.StatusBadRequest, rec.Code, "[AC-068] %s must be 400", name)
			assertNoCommandCreated(t, repo, "[AC-068] "+name)
		})
	}
}

// Covers AC-068. Where the JSON is accepted, what is stored is exactly what the
// closed set allows, so a duplicate or an escape never smuggles a second value.
func TestSendCommand_PD_AC068_QA_AcceptedSpellingsStoreTheKnownKeys(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		stored map[string]interface{}
	}{
		{"escaped lower-case mode is the same key", `{"action":"os_update","params":{"mode":"security"}}`,
			map[string]interface{}{"mode": "security"}},
		{"escaped value", `{"action":"os_update","params":{"mode":"repair"}}`,
			map[string]interface{}{"mode": "repair"}},
		{"duplicate mode, last one valid", `{"action":"os_update","params":{"mode":"nonsense","mode":"repair"}}`,
			map[string]interface{}{"mode": "repair"}},
		{"duplicate params merge into one valid set", `{"action":"os_update","params":{"mode":"full"},"params":{"exclude_extra_updaters":true}}`,
			map[string]interface{}{"mode": "full", "exclude_extra_updaters": true}},
		{"server-owned keys in another case are dropped, as the ADD says", `{"action":"os_update","params":{"mode":"full","Extra_Updater_Budget":true,"INCLUDE_REBOOT_CLASS":true}}`,
			map[string]interface{}{"mode": "full"}},
		{"params null means no params", `{"action":"os_update","params":null}`,
			map[string]interface{}{}},
		{"duplicate action key", `{"action":"os_update","action":"os_update","params":{"mode":"full"}}`,
			map[string]interface{}{"mode": "full"}},
	}
	for _, tc := range cases {
		t.Run("[AC-068] "+tc.name, func(t *testing.T) {
			h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

			rec := postCommand(t, h, tc.body)

			require.Equal(t, http.StatusCreated, rec.Code, "body: %s", rec.Body.String())
			stored := onlyCommand(t, repo).Params
			assert.Equal(t, tc.stored, stored)
			assert.NoError(t, models.CheckOSUpdateParams(stored, true), "what is stored passes the agent's check")
		})
	}
}

// Covers AC-068. The body is cut at its limit before it is parsed, so a huge
// request is refused without being read into memory.
func TestBulkPatch_PD_AC068_BodyIsBounded(t *testing.T) {
	e := newPathEnv(t, true)
	body := &countingReader{r: strings.NewReader(`{"mode":"full"` + strings.Repeat(" ", 1<<20) + `}`)}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/fleet/bulk-patch", body)
	rec := httptest.NewRecorder()

	e.h.BulkPatchDevices(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, e.repo.All(), "no command of any kind for any host")
	assert.LessOrEqual(t, body.n, 2*maxBulkPatchBody, "bytes read")
}

// countingReader counts the bytes read from r.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// Covers AC-068, SEC-008. A refusal never echoes what the caller sent.
func TestSendCommand_PD_AC068_QA_ErrorBodyDoesNotReflectTheRequest(t *testing.T) {
	const marker = "ZQ_MARKER_7f3a"
	bodies := []string{
		`{"action":"os_update","params":{"mode":"` + marker + `"}}`,
		`{"action":"os_update","params":{"` + marker + `":1}}`,
		`{"action":"os_update","` + marker + `":{"mode":"full"}}`,
		`{"action":"os_update","params":{"mode":"full","packages":["` + marker + `"]}}`,
	}
	for _, body := range bodies {
		h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

		rec := postCommand(t, h, body)

		require.Equal(t, http.StatusBadRequest, rec.Code, body)
		assert.NotContains(t, rec.Body.String(), marker, "[SEC-008] the answer does not repeat request text")
		assertNoCommandCreated(t, repo, body)
	}
}

// Covers AC-068, C21, SEC-019 for the whole fleet.
func TestBulkPatch_PD_AC068_QA_JSONEdgeCases(t *testing.T) {
	refused := map[string]string{
		"escaped capital Mode":         `{"Mode":"full"}`,
		"escaped extra key":            `{"mode":"full","force":1}`,
		"duplicate mode, last unknown": `{"mode":"full","mode":"nonsense"}`,
		"duplicate mode, last null":    `{"mode":"repair","mode":null}`,
		"nested object as mode":        `{"mode":{"mode":"full"}}`,
		"number as mode":               `{"mode":1}`,
		"mode with trailing space":     `{"mode":"full "}`,
		"mode with null byte":          `{"mode":"full\u0000"}`,
		"mode with sql payload":        `{"mode":"full';--"}`,
		"number body":                  `5`,
		"text after an empty object":   `{}garbage`,
		"second object after the body": `{}{"mode":"repair"}`,
		"true body":                    `true`,
		"long unknown mode":            `{"mode":"` + strings.Repeat("x", 100000) + `"}`,
		"long unknown key":             `{"` + strings.Repeat("k", 100000) + `":1}`,
		"duplicate key, extra last":    `{"mode":"full","mode":"full","x":1}`,
	}
	for name, body := range refused {
		t.Run("[AC-068] [C21] refused: "+name, func(t *testing.T) {
			e := newPathEnv(t, true)

			rec := e.post("/api/v1/fleet/bulk-patch", "/api/v1/fleet/bulk-patch", body, e.h.BulkPatchDevices)

			require.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
			assert.Empty(t, e.repo.All(), "no command of any kind for any host")
		})
	}

	accepted := map[string]string{
		"escaped lower-case key":                     `{"mode":"repair"}`,
		"duplicate mode, last valid":                 `{"mode":"nonsense","mode":"repair"}`,
		"empty object with space and newline inside": "{ \n }",
	}
	want := map[string]string{
		"escaped lower-case key":                     "repair",
		"duplicate mode, last valid":                 "repair",
		"empty object with space and newline inside": "full",
	}
	for name, body := range accepted {
		t.Run("[AC-068] accepted: "+name, func(t *testing.T) {
			e := newPathEnv(t, true)

			rec := e.post("/api/v1/fleet/bulk-patch", "/api/v1/fleet/bulk-patch", body, e.h.BulkPatchDevices)

			require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
			cmds := e.commandsOf(models.ActionOSUpdate)
			require.Len(t, cmds, 1)
			assert.Equal(t, map[string]interface{}{"mode": want[name]}, cmds[0].Params)
		})
	}
}

// Covers AC-068, SEC-008. A bulk-patch refusal never echoes the request either.
func TestBulkPatch_PD_AC068_QA_ErrorBodyDoesNotReflectTheRequest(t *testing.T) {
	const marker = "ZQ_MARKER_9c1e"
	for _, body := range []string{`{"mode":"` + marker + `"}`, `{"` + marker + `":1}`} {
		e := newPathEnv(t, true)

		rec := e.post("/api/v1/fleet/bulk-patch", "/api/v1/fleet/bulk-patch", body, e.h.BulkPatchDevices)

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.NotContains(t, rec.Body.String(), marker, "[SEC-008] the answer does not repeat request text")
	}
}
