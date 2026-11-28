package tui_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nikhil-sharma-b/reqscope/internal/project"
	"github.com/nikhil-sharma-b/reqscope/internal/tui"
)

const contractPetstore = `openapi: 3.0.3
info: {title: Petstore, version: '1'}
servers:
  - {url: 'https://petstore.example/v2', description: production}
security: [{api_key: []}]
paths:
  /pets/{petId}:
    parameters:
      - {name: petId, in: path, required: true, schema: {type: integer, format: int64, minimum: 1}}
    get:
      summary: Find pet by ID
      description: Returns a single pet.
      operationId: getPetById
      tags: [pets]
      parameters:
        - {name: include, in: query, schema: {type: string, enum: [owner, photos]}}
        - {name: X-Request-Id, in: header, schema: {type: string, format: uuid}, example: 3f2a9c1e}
      responses:
        '200':
          description: OK
          headers:
            X-Rate-Limit: {description: calls left this hour, schema: {type: integer}}
          links:
            GetOwner: {operationId: getOwner}
          content: {application/json: {schema: {$ref: '#/components/schemas/Pet'}}}
        '404': {description: Pet not found, content: {application/json: {schema: {$ref: '#/components/schemas/Error'}}}}
    put:
      summary: Update a pet
      requestBody:
        required: true
        content: {application/json: {schema: {$ref: '#/components/schemas/Owned'}}}
      responses:
        '200': {description: OK}
components:
  securitySchemes:
    api_key: {type: apiKey, in: header, name: X-API-Key}
  schemas:
    Pet:
      type: object
      required: [name]
      properties:
        id: {type: integer, format: int64, readOnly: true}
        name: {type: string, example: doggie}
        category: {$ref: '#/components/schemas/Category'}
        tags: {type: array, items: {$ref: '#/components/schemas/Tag'}}
        status: {type: string, enum: [available, sold]}
    Category:
      type: object
      properties:
        id: {type: integer}
        title: {type: string, maxLength: 40}
    Tag:
      type: object
      description: A label for grouping pets.
      required: [name]
      properties:
        id: {type: integer}
        name: {type: string, pattern: '^[a-z0-9-]+$'}
      example: {id: 1, name: good-boy}
    Error:
      type: object
      properties:
        code: {type: integer}
        message: {type: string}
        details: {not: {type: string}}
    Owned:
      type: object
      properties:
        name: {type: string}
        owner:
          oneOf:
            - {type: object, properties: {first: {type: string}}}
            - {type: object, properties: {company: {type: string}}}
`

func contractModel(t *testing.T, size ...int) *tui.Model {
	t.Helper()
	root := t.TempDir()
	if _, err := project.Init(root, "Petstore", false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "api.yaml")
	if err := os.WriteFile(file, []byte(contractPetstore), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := project.ImportSpecification(root, file, false); err != nil {
		t.Fatal(err)
	}
	return newModel(t, root, size...)
}

// browseSchemas lists the schemas through the command menu.
func browseSchemas(m *tui.Model) {
	press(m, ":")
	typeText(m, "browse schemas")
	press(m, "enter")
}

// openContract opens the contract of the endpoint whose row holds text from
// its focused preview pane.
func openContract(t *testing.T, m *tui.Model, text string) {
	t.Helper()
	moveTo(t, m, text)
	press(m, "tab", "enter")
}

func TestContractOpensFromThePreviewPaneAndTheCommandMenu(t *testing.T) {
	m := contractModel(t)
	openContract(t, m, "Find pet by ID")
	wantScreen(t, m, "GET /pets/{petId} · contract", "Find pet by ID", "operationId getPetById",
		"Servers", "https://petstore.example/v2", "Security", "api_key", "apiKey · header X-API-Key",
		"Parameters", "petId", "integer · required · int64 · min 1", "include", "enum owner | photos",
		"X-Request-Id", "example 3f2a9c1e", "Request body", "none", "Responses", "▸ 200", "Pet →", "esc back to Endpoints")
	press(m, "esc")
	wantScreen(t, m, "Endpoints")
	rejectScreen(t, m, "· contract")

	press(m, ":")
	typeText(m, "view contract")
	press(m, "enter")
	wantScreen(t, m, "GET /pets/{petId} · contract")
	press(m, "esc", "esc", "v")
	rejectScreen(t, m, "· contract")
	wantScreen(t, m, "v does nothing here")
}

func TestContractExpandsASchemaFollowsARefAndReturns(t *testing.T) {
	m := contractModel(t)
	openContract(t, m, "Find pet by ID")
	moveTo(t, m, "200")
	press(m, "enter")
	wantScreen(t, m, "▾ 200", "│ name", "string · required · example \"doggie\"", "read-only",
		"▸ category", "Category → · optional", "tags", "Tag[] →", "enum available | sold", "enter collapse")
	moveTo(t, m, "category")
	press(m, "enter")
	wantScreen(t, m, "▾ category", "│ │ title", "max 40 chars")

	moveTo(t, m, "tags")
	wantScreen(t, m, "→ open Tag")
	press(m, "right")
	wantScreen(t, m, "Tag  ← GET /pets/{petId}", "A label for grouping pets.", "#/components/schemas/Tag",
		"Fields", "pattern ^[a-z0-9-]+$", "Used by", "GET /pets/{petId} · response 200 › tags",
		"Example", "good-boy", "esc back to GET /pets/{petId}")
	press(m, "esc")
	wantScreen(t, m, "GET /pets/{petId} · contract", "▾ 200", "▾ category")
	if !selected(m, "tags") {
		t.Fatalf("tags not selected after returning:\n%s", screen(m))
	}
}

func TestContractSaysWhatIsNotValidated(t *testing.T) {
	m := contractModel(t)
	openContract(t, m, "Update a pet")
	wantScreen(t, m, "PUT /pets/{petId} · contract", "▲ 1 part of this contract is not validated",
		"responses are not checked in those parts", "content application/json · required", "▾ Owned →",
		"oneOf option 1 | option 2", "not validated", "oneOf without a discriminator can't be told apart")
}

func TestBrowseSchemasListsThemAndReturnsToTheSelectedRow(t *testing.T) {
	m := contractModel(t)
	moveTo(t, m, "Update a pet")
	press(m, ":")
	typeText(m, "browse schemas")
	press(m, "enter")
	wantScreen(t, m, "Schemas 5", "Category", "object · 2 fields · used by 1 operation",
		"Owned", "▲ 1 part not validated", "Pet", "object · 5 fields · used by 1 operation", "enter open schema", "esc back to Endpoints")
	rejectScreen(t, m, "Preview")
	moveTo(t, m, "Tag")
	press(m, "enter")
	wantScreen(t, m, "Tag", "Fields", "esc back to Schemas")
	press(m, "esc")
	if !selected(m, "Tag") {
		t.Fatalf("Tag not selected after returning:\n%s", screen(m))
	}
	press(m, "esc")
	wantScreen(t, m, "Endpoints")
	if !selected(m, "Update a pet") {
		t.Fatalf("endpoint selection lost:\n%s", screen(m))
	}
}

func TestLongContractShowsItsPositionInThePaneTitle(t *testing.T) {
	m := contractModel(t, 80, 24)
	moveTo(t, m, "Find pet by ID")
	press(m, "tab", "enter")
	moveTo(t, m, "200")
	press(m, "enter")
	title := strings.Split(screen(m), "\n")[2]
	if !strings.Contains(title, "· contract") || !regexp.MustCompile(`\d+–\d+ of \d+`).MatchString(title) {
		t.Fatalf("no position in the pane title:\n%s", screen(m))
	}
	press(m, "G")
	wantScreen(t, m, "End of contract.")
}

func TestContractEndsWithHeadersLinksCallbacksAndDiagnostics(t *testing.T) {
	m := contractModel(t)
	openContract(t, m, "Find pet by ID")
	press(m, "G")
	wantScreen(t, m, "Response headers  200", "X-Rate-Limit", "integer · optional · calls left this hour",
		"Links", "200 › GetOwner", "operationId getOwner", "links are not supported yet",
		"Callbacks", "Diagnostics", "▲ 404 › details", "not validated: \"not\" is unsupported",
		"not validated: \"links\" is unsupported", "End of contract.")
	press(m, "esc", "esc")
	openContract(t, m, "Update a pet")
	press(m, "G")
	wantScreen(t, m, "Response headers", "Links", "Callbacks", "Diagnostics", "▲ request body › owner", "End of contract.")
}
