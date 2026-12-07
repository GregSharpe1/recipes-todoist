package app

import (
	"bytes"
	"context"
	"database/sql"
	"html/template"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"todoist-recipes/importers"
	"todoist-recipes/internal/db"
)

type reviewTestImporter struct{}

func (reviewTestImporter) CanHandle(*url.URL) bool { return true }

func (reviewTestImporter) Import(_ context.Context, req importers.ImportRequest) (importers.ImportedRecipe, error) {
	recipe := importers.ImportedRecipe{
		Name: "Example dish", Ingredients: []string{"1 onion"}, SourceURL: req.URL, SourceName: "Example",
		Warnings: []string{"Published servings retained."},
	}
	if strings.HasSuffix(req.URL, "/with-method") {
		recipe.Method = []string{"Slice <thinly>.", "Fry & serve."}
		recipe.TimeMinutes = 45
	}
	return recipe, nil
}

func TestReviewImportedMethodAndOpenRecipePage(t *testing.T) {
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "recipes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.EnsureSchema(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	tmpl := template.Must(template.ParseFiles("../../templates/index.html", "../../templates/recipe.html", "../../templates/regular-list.html", "../../templates/regular-cover-picker.html", "../../templates/qr.html"))
	app := &App{
		tmpl: tmpl, repo: db.NewRepository(database),
		importerRegistry: importers.NewRegistry(reviewTestImporter{}),
	}
	routes := app.routes()
	request := func(req *http.Request) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		routes.ServeHTTP(recorder, req)
		return recorder
	}
	importRecipe := func(source string) string {
		t.Helper()
		form := url.Values{"import_url": {source}}
		req := httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := request(req)
		if response.Code != http.StatusOK {
			t.Fatalf("import status = %d", response.Code)
		}
		return response.Body.String()
	}
	const source = "https://www.bbc.co.uk/food/recipes/with-method"
	dashboard := request(httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
	if strings.Contains(dashboard, `action="/api/import"`) || strings.Contains(dashboard, `action="/api/recipes?tab=add"`) {
		t.Fatal("dashboard must not contain either recipe form")
	}
	assertContainsInOrder(t, dashboard, `href="/?tab=add">Add Recipe</a>`, `href="/?tab=add">Add your first recipe</a>`)
	addTab := request(httptest.NewRequest(http.MethodGet, "/?tab=add", nil)).Body.String()
	assertContainsInOrder(t, addTab, `href="/?tab=add" aria-current="page"`, `<h2>Add Recipe</h2>`, `action="/api/recipes?tab=add"`)
	importTab := request(httptest.NewRequest(http.MethodGet, "/?tab=import", nil)).Body.String()
	assertContainsInOrder(t, importTab, `href="/?tab=import" aria-current="page"`, `action="/api/import"`)
	if strings.Contains(importTab, `action="/api/recipes`) {
		t.Fatal("import tab must wait for an import before showing the review form")
	}
	assertContainsInOrder(t, importRecipe(""), `href="/?tab=import" aria-current="page"`, "import URL is required", `action="/api/import"`)
	assertContainsInOrder(t, importRecipe(source), "Published servings retained.", `action="/api/recipes?tab=import"`,
		`name="time_minutes" type="number" min="1" value="45"`, `id="method-builder"`,
		"Slice &lt;thinly&gt;.</textarea>", "Fry &amp; serve.</textarea>")
	assertContainsInOrder(t, importRecipe("https://example.com/without-method"),
		"Published servings retained.", "No method was imported; add it manually if needed.",
		`name="time_minutes" type="number" min="1" value=""`, `placeholder="Method step"></textarea>`)

	submit := func(tab string, fields ...[2]string) *httptest.ResponseRecorder {
		t.Helper()
		body := new(bytes.Buffer)
		form := multipart.NewWriter(body)
		for _, field := range fields {
			if err := form.WriteField(field[0], field[1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/recipes?tab="+tab, body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		return request(req)
	}
	failed := submit("import", [2]string{"source_url", source}, [2]string{"ingredient_name[]", "onion"},
		[2]string{"ingredient_measurement[]", "1"}, [2]string{"method_step[]", "Slice finely."}, [2]string{"time_minutes", "40"})
	assertContainsInOrder(t, failed.Body.String(), `href="/?tab=import" aria-current="page"`, "recipe name is required",
		`action="/api/recipes?tab=import"`, `name="time_minutes" type="number" min="1" value="40"`,
		`aria-label="Ingredient" value="onion"`, `aria-label="Measurement" value="1"`,
		"Slice finely.</textarea>")
	failedAdd := submit("add", [2]string{"name", "Manual recipe"}, [2]string{"method_step[]", "Slice finely."})
	assertContainsInOrder(t, failedAdd.Body.String(), `href="/?tab=add" aria-current="page"`, "at least one ingredient is required",
		`action="/api/recipes?tab=add"`, `value="Manual recipe"`, "Slice finely.</textarea>")

	fields := [][2]string{
		{"name", "Example dish"}, {"source_url", source}, {"ingredient_name[]", "1 onion"},
		{"method_step[]", "Slice finely."}, {"method_step[]", "Fry & serve."}, {"time_minutes", "40"},
	}
	if response := submit("import", fields...); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?notice=recipe+added" {
		t.Fatalf("save = %d, %q", response.Code, response.Header().Get("Location"))
	}
	recipes, err := app.listRecipes(context.Background())
	if err != nil || len(recipes) != 1 {
		t.Fatalf("saved recipes = %v, %v", recipes, err)
	}
	id := recipes[0].ID
	if err := app.updateRecipeImagePath(context.Background(), id, "/uploads/example.jpg"); err != nil {
		t.Fatal(err)
	}

	page := request(httptest.NewRequest(http.MethodGet, "/recipes/"+id, nil))
	if page.Code != http.StatusOK {
		t.Fatalf("recipe page status = %d", page.Code)
	}
	assertContainsInOrder(t, page.Body.String(), `class="display-title">Example dish</h1>`, `Time to make: 40 min`,
		`form="todoist-ingredients">Add to Todoist</button>`,
		`href="/?edit=`+id+`">Edit</a>`, `href="`+source+`">Open Original</a>`,
		`action="/api/recipes/`+id+`/delete"`, `>Remove</button>`, `src="/uploads/example.jpg"`,
		`action="/api/push/`+id+`?view=detail"`, `name="ingredient_idx[]" value="0" checked> <span>1 onion</span>`,
		"<li>Slice finely.</li>", "<li>Fry &amp; serve.</li>")
	if strings.Contains(page.Body.String(), "Show QR Code") {
		t.Fatal("recipe detail must not offer a QR code")
	}
	qrPage := request(httptest.NewRequest(http.MethodGet, "/recipes/"+id+"/qr", nil))
	if qrPage.Code != http.StatusOK {
		t.Fatalf("QR page status = %d", qrPage.Code)
	}
	assertContainsInOrder(t, qrPage.Body.String(), `class="display-title">Example dish</h1>`, `src="/qr/`+id+`"`, ">Print</button>")

	dashboard = request(httptest.NewRequest(http.MethodGet, "/?edit="+id, nil)).Body.String()
	assertContainsInOrder(t, dashboard, `href="/recipes/`+id+`">View Recipe</a>`, "</article>",
		`id="edit-modal-`+id+`" data-recipe-edit-modal`,
		`name="time_minutes" type="number" min="1" value="40"`, "Slice finely.", "Fry &amp; serve.")
	_, card, _ := strings.Cut(dashboard, `<article class="card">`)
	card, _, _ = strings.Cut(card, "</article>")
	assertContainsInOrder(t, card, `class="recipe-photo-link" href="/recipes/`+id+`"`, `src="/uploads/example.jpg"`,
		`href="/recipes/`+id+`">Example dish</a>`, `>40 min</span>`, `>View Recipe</a>`)
	if strings.Count(card, "<a ") != 3 || strings.Count(card, "<button ") != 2 ||
		!strings.Contains(card, ">View Recipe</a>") || !strings.Contains(card, ">Add to Todoist</button>") {
		t.Fatalf("unexpected recipe card actions: %s", card)
	}
	if strings.Contains(card, "Slice finely.") || strings.Contains(card, "Method") {
		t.Fatal("dashboard must not show a Method preview")
	}
	if strings.Contains(card, "Imported from") {
		t.Fatal("recipe card must not show an import source badge")
	}

	manualSave := submit("add", [2]string{"name", "Manual recipe"}, [2]string{"ingredient_name[]", "1 onion"})
	if manualSave.Code != http.StatusSeeOther || manualSave.Header().Get("Location") != "/?notice=recipe+added" {
		t.Fatalf("manual save = %d, %q", manualSave.Code, manualSave.Header().Get("Location"))
	}
	assertContainsInOrder(t, request(httptest.NewRequest(http.MethodGet, manualSave.Header().Get("Location"), nil)).Body.String(),
		"recipe added", `">Manual recipe</a></h3>`)

	const favouritesPath = "/?favourites=1"
	favouritePath := "/api/recipes/" + id + "/favourite"
	detailPath := "/recipes/" + id
	setFavourite := func(path, value, destination string) {
		t.Helper()
		form := url.Values{"favourite": {value}}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := request(req)
		if response.Code != http.StatusSeeOther || response.Header().Get("Location") != destination {
			t.Fatalf("set favourite = %d, %q; want redirect to %s", response.Code, response.Header().Get("Location"), destination)
		}
	}
	assertContainsInOrder(t, card, `class="recipe-media"`, `src="/uploads/example.jpg"`,
		`class="favourite-control" method="post" action="`+favouritePath+`"`,
		`aria-label="Favourite: Example dish" aria-pressed="false"`, `class="card-body"`)
	setFavourite(favouritePath, "1", "/")
	setFavourite(favouritePath, "1", "/") // A repeated submission doesn't toggle the star back.
	filtered := request(httptest.NewRequest(http.MethodGet, favouritesPath, nil)).Body.String()
	assertContainsInOrder(t, filtered, `href="/?favourites=1" aria-current="page"`,
		`action="`+favouritePath+`?favourites=1"`, `aria-label="Favourite: Example dish" aria-pressed="true"`,
		`">Example dish</a></h3>`)
	if strings.Contains(filtered, "Manual recipe") {
		t.Fatal("favourites filter included an unstarred recipe")
	}
	detail := request(httptest.NewRequest(http.MethodGet, detailPath, nil)).Body.String()
	assertContainsInOrder(t, detail, `class="recipe-media"`, `src="/uploads/example.jpg"`,
		`action="`+favouritePath+`?view=detail"`, `aria-label="Favourite: Example dish" aria-pressed="true"`)
	setFavourite(favouritePath+"?view=detail", "0", detailPath)
	detail = request(httptest.NewRequest(http.MethodGet, detailPath, nil)).Body.String()
	assertContainsInOrder(t, detail, `action="`+favouritePath+`?view=detail"`, `aria-label="Favourite: Example dish" aria-pressed="false"`)
	setFavourite(favouritePath+"?view=detail", "1", detailPath)
	setFavourite(favouritePath+"?favourites=1", "0", favouritesPath)
	filtered = request(httptest.NewRequest(http.MethodGet, favouritesPath, nil)).Body.String()
	assertContainsInOrder(t, filtered, "No favourites yet.")

	const under30Path = "/?time=under-30"
	filtered = request(httptest.NewRequest(http.MethodGet, under30Path, nil)).Body.String()
	assertContainsInOrder(t, filtered, "No recipes in this time range.")
	for _, recipe := range []Recipe{
		{ID: "quick", Name: "Quick dish", TimeMinutes: 29},
		{ID: "thirty", Name: "Thirty-minute dish", TimeMinutes: 30},
		{ID: "sixty", Name: "Sixty-minute dish", TimeMinutes: 60},
		{ID: "slow", Name: "Slow dish", TimeMinutes: 61},
	} {
		if inserted, err := app.insertRecipe(context.Background(), recipe); err != nil || !inserted {
			t.Fatalf("insert recipe %s = %v, %v", recipe.ID, inserted, err)
		}
	}
	for _, filter := range []struct {
		path  string
		cards []string
	}{
		{under30Path, []string{"quick"}},
		{"/?time=30-60", []string{"thirty", "sixty", id}},
		{"/?time=over-60", []string{"slow"}},
	} {
		page := request(httptest.NewRequest(http.MethodGet, filter.path, nil)).Body.String()
		assertContainsInOrder(t, page, `href="`+filter.path+`" aria-current="page"`)
		if count := strings.Count(page, `<article class="card">`); count != len(filter.cards) {
			t.Fatalf("filter %s returned %d cards, want %d", filter.path, count, len(filter.cards))
		}
		for _, cardID := range filter.cards {
			assertContainsInOrder(t, page, `action="/api/recipes/`+cardID+`/favourite`+strings.TrimPrefix(filter.path, "/")+`"`,
				`class="card-title-link" href="/recipes/`+cardID+`"`)
		}
	}
	setFavourite("/api/recipes/quick/favourite?time=under-30", "1", under30Path)

	const listID = "staples"
	inserted, err := app.insertRegularList(context.Background(), RegularList{
		ID: listID, Name: "Cupboard Staples", Items: []string{"Tea & coffee", "Rice"},
	})
	if err != nil || !inserted {
		t.Fatalf("insert regular list = %v, %v", inserted, err)
	}
	const listPath = "/regular-lists/" + listID
	regular := request(httptest.NewRequest(http.MethodGet, "/?tab=regular", nil))
	assertContainsInOrder(t, regular.Body.String(), `src="/static/regular-covers/groceries.svg"`, `href="`+listPath+`">Cupboard Staples</a>`)
	markup, _, _ := strings.Cut(regular.Body.String(), "<script")
	if strings.Contains(markup, "<button") {
		t.Fatal("regular lists overview must not render any buttons")
	}
	listPage := request(httptest.NewRequest(http.MethodGet, listPath, nil))
	if listPage.Code != http.StatusOK {
		t.Fatalf("regular list page status = %d", listPage.Code)
	}
	assertContainsInOrder(t, listPage.Body.String(), `href="/?tab=regular">Back to regular items</a>`,
		`class="display-title">Cupboard Staples</h1>`, `form="todoist-items">Add to Todoist</button>`,
		`href="`+listPath+`?edit=1">Edit</a>`, `action="/api/regular-lists/staples/delete?tab=regular"`,
		`action="/api/push/regular/staples?view=detail"`, "Tea &amp; coffee", "Rice")

	t.Setenv("TODOIST_API_TOKEN", "")
	for pushPath, detailPath := range map[string]string{
		"/api/push/" + id:             "/recipes/" + id,
		"/api/push/regular/" + listID: listPath,
	} {
		pushed := request(httptest.NewRequest(http.MethodPost, pushPath+"?view=detail", nil))
		location := pushed.Header().Get("Location")
		if pushed.Code != http.StatusSeeOther || location != detailPath+"?error=TODOIST_API_TOKEN+is+not+set" {
			t.Fatalf("push from %s = %d, %q", detailPath, pushed.Code, location)
		}
		result := request(httptest.NewRequest(http.MethodGet, location, nil))
		assertContainsInOrder(t, result.Body.String(), `role="alert">TODOIST_API_TOKEN is not set</p>`)
	}

	const saveItemsPath = "/api/regular-lists/" + listID + "/items/save?view=edit"
	editPage := request(httptest.NewRequest(http.MethodGet, listPath+"?edit=1", nil))
	assertContainsInOrder(t, editPage.Body.String(), "Edit shopping list", `action="`+saveItemsPath+`"`,
		`value="Tea &amp; coffee"`, `value="Rice"`, `name="cover" value="groceries" checked`, `href="`+listPath+`">Cancel</a>`, "Save Changes")
	saveItems := func(cover string, items ...string) *httptest.ResponseRecorder {
		form := url.Values{"item_text[]": items}
		if cover != "" {
			form.Set("cover", cover)
		}
		req := httptest.NewRequest(http.MethodPost, saveItemsPath, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return request(req)
	}
	if response := saveItems("", ""); response.Code != http.StatusSeeOther ||
		response.Header().Get("Location") != listPath+"?edit=1&error=at+least+one+item+is+required" {
		t.Fatalf("invalid list edit = %d, %q", response.Code, response.Header().Get("Location"))
	}
	saved := saveItems("pantry", "Tea & coffee", "Rice")
	location := saved.Header().Get("Location")
	if saved.Code != http.StatusSeeOther || location != listPath+"?notice=regular+list+saved" {
		t.Fatalf("cover edit = %d, %q", saved.Code, location)
	}
	assertContainsInOrder(t, request(httptest.NewRequest(http.MethodGet, location, nil)).Body.String(),
		`class="detail-photo" src="/static/regular-covers/pantry.svg"`, "regular list saved", "Tea &amp; coffee", "Rice")
	assertContainsInOrder(t, request(httptest.NewRequest(http.MethodGet, "/?tab=regular", nil)).Body.String(),
		`src="/static/regular-covers/pantry.svg"`, `href="`+listPath+`">Cupboard Staples</a>`)

	saved = saveItems("", "Pasta", "Rice")
	location = saved.Header().Get("Location")
	if saved.Code != http.StatusSeeOther || location != listPath+"?notice=regular+list+items+saved" {
		t.Fatalf("list edit = %d, %q", saved.Code, location)
	}
	assertContainsInOrder(t, request(httptest.NewRequest(http.MethodGet, location, nil)).Body.String(),
		`class="detail-photo" src="/static/regular-covers/pantry.svg"`, "regular list items saved", "Pasta", "Rice")

	removed := request(httptest.NewRequest(http.MethodPost, "/api/regular-lists/"+listID+"/delete?tab=regular", nil))
	if removed.Code != http.StatusSeeOther || removed.Header().Get("Location") != "/?notice=regular+list+archived&tab=regular" {
		t.Fatalf("list archive = %d, %q", removed.Code, removed.Header().Get("Location"))
	}
	for _, path := range []string{listPath, "/regular-lists/missing"} {
		if got := request(httptest.NewRequest(http.MethodGet, path, nil)).Code; got != http.StatusNotFound {
			t.Errorf("status for %q = %d, want 404", path, got)
		}
	}
}

func TestRecipePageWithoutMethodAndForInactiveIDs(t *testing.T) {
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "recipes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ctx := context.Background()
	if err := db.EnsureSchema(ctx, database); err != nil {
		t.Fatal(err)
	}
	app := &App{
		tmpl: template.Must(template.ParseFiles("../../templates/recipe.html")),
		repo: db.NewRepository(database),
	}
	if inserted, err := app.insertRecipe(ctx, Recipe{ID: "plain", Name: "Plain", Ingredients: []string{"1 onion"}}); err != nil || !inserted {
		t.Fatalf("insert = %v, %v", inserted, err)
	}
	routes := app.routes()
	open := func(id string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		routes.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/recipes/"+id, nil))
		return response
	}
	page := open("plain")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "No method recorded") ||
		strings.Contains(page.Body.String(), "Open Original") || strings.Contains(page.Body.String(), `class="detail-photo"`) {
		t.Fatalf("unexpected empty-Method recipe page: %d %s", page.Code, page.Body.String())
	}
	removed := httptest.NewRecorder()
	routes.ServeHTTP(removed, httptest.NewRequest(http.MethodPost, "/api/recipes/plain/delete", nil))
	if removed.Code != http.StatusSeeOther || removed.Header().Get("Location") != "/?notice=recipe+archived" {
		t.Fatalf("archive = %d, %q", removed.Code, removed.Header().Get("Location"))
	}
	for _, id := range []string{"plain", "missing"} {
		if got := open(id).Code; got != http.StatusNotFound {
			t.Errorf("status for %q = %d, want 404", id, got)
		}
	}
}

func assertContainsInOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		_, after, found := strings.Cut(text, part)
		if !found {
			t.Fatalf("missing or out of order: %q", part)
		}
		text = after
	}
}
