package app

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"todoist-recipes/importers"
	"todoist-recipes/internal/db"
)

func (a *App) indexHandler(w http.ResponseWriter, r *http.Request) {
	tab := currentTab(r)
	var filter string
	if tab == "recipes" {
		filter = currentRecipeFilter(r.URL.Query())
	}
	var data indexData
	if tab == "recipes" || tab == "regular" {
		var err error
		data, err = a.buildIndexData(r.Context(), filter)
		if err != nil {
			http.Error(w, "failed to load recipes", http.StatusInternalServerError)
			return
		}
	}

	data.ActiveTab = tab
	data.Error = r.URL.Query().Get("error")
	data.Notice = r.URL.Query().Get("notice")

	a.renderIndex(w, data)
}

func (a *App) renderIndex(w http.ResponseWriter, data indexData) {
	if data.ActiveTab == "regular-add" {
		data.RegularCovers = regularCovers
		data.SelectedCover = regularCoverFor(data.SelectedCover).ID
	}
	if err := a.tmpl.Execute(w, data); err != nil {
		http.Error(w, "template render failed", http.StatusInternalServerError)
	}
}

func (a *App) importRecipeHandler(w http.ResponseWriter, r *http.Request) {
	data := indexData{ActiveTab: "import"}
	if err := r.ParseForm(); err != nil {
		data.Error = "invalid import form"
		a.renderIndex(w, data)
		return
	}

	importURL := strings.TrimSpace(r.FormValue("import_url"))
	data.ImportURL = importURL
	if importURL == "" {
		data.Error = "import URL is required"
		a.renderIndex(w, data)
		return
	}

	imported, err := a.importerRegistry.Import(r.Context(), importers.ImportRequest{URL: importURL, TargetServings: 2})
	if err != nil {
		msg := "import failed"
		switch {
		case errors.Is(err, importers.ErrUnsupportedSource):
			msg = "unsupported source URL (currently gousto.co.uk, bbcgoodfood.com, and bbc.co.uk/food)"
		case errors.Is(err, importers.ErrFetchFailed):
			msg = "failed to fetch recipe page"
		case errors.Is(err, importers.ErrParseFailed):
			msg = "could not extract ingredients from this recipe page"
		}
		data.Error = msg
		a.renderIndex(w, data)
		return
	}
	data.Notice = "recipe imported from " + imported.SourceName + " - review and save"
	data.Warnings = imported.Warnings
	data.ReviewImport = true
	data.PrefillName = imported.Name
	data.PrefillMethod = imported.Method
	if imported.TimeMinutes > 0 {
		data.PrefillTime = strconv.Itoa(imported.TimeMinutes)
	}
	data.PrefillSourceURL = imported.SourceURL
	data.PrefillImageURL = resolveImportedImageURL(imported.SourceURL, imported.ImageURL)
	for _, ingredient := range imported.Ingredients {
		name, measurement := splitIngredientForPrefill(ingredient)
		if strings.TrimSpace(name) != "" {
			data.PrefillRows = append(data.PrefillRows, prefillRow{Name: name, Measurement: measurement})
		}
	}
	a.renderIndex(w, data)
}

func (a *App) buildIndexData(ctx context.Context, filter string) (indexData, error) {
	recipes, err := a.listRecipes(ctx)
	if err != nil {
		return indexData{}, err
	}
	regularLists, err := a.listRegularLists(ctx)
	if err != nil {
		return indexData{}, err
	}

	data := indexData{RecipeFilter: filter}
	for _, recipe := range recipes {
		if !matchesRecipeFilter(recipe, filter) {
			continue
		}
		data.Recipes = append(data.Recipes, recipeCard{
			ID:                   recipe.ID,
			Name:                 recipe.Name,
			ImagePath:            recipe.ImagePath,
			Ingredients:          recipe.Ingredients,
			Method:               recipe.Method,
			TimeMinutes:          recipe.TimeMinutes,
			Favourite:            recipe.Favourite,
			QRPath:               "/qr/" + recipe.ID,
			PushPath:             "/api/push/" + recipe.ID,
			UpdatePhotoPath:      "/api/recipes/" + recipe.ID + "/photo",
			RemovePhotoPath:      "/api/recipes/" + recipe.ID + "/photo/remove",
			AddIngredientPath:    "/api/recipes/" + recipe.ID + "/ingredients/add",
			RemoveIngredientPath: "/api/recipes/" + recipe.ID + "/ingredients/remove",
			UpdateIngredientPath: "/api/recipes/" + recipe.ID + "/ingredients/update",
			SaveIngredientsPath:  "/api/recipes/" + recipe.ID + "/ingredients/save",
		})
	}
	for _, list := range regularLists {
		data.RegularLists = append(data.RegularLists, regularListCard{
			ID:        list.ID,
			Name:      list.Name,
			CoverPath: regularCoverFor(list.Cover).Path,
		})
	}

	return data, nil
}

func currentRecipeFilter(query url.Values) string {
	if query.Get("favourites") == "1" {
		return "favourites"
	}
	switch filter := query.Get("time"); filter {
	case "under-30", "30-60", "over-60":
		return filter
	default:
		return ""
	}
}

func matchesRecipeFilter(recipe Recipe, filter string) bool {
	switch filter {
	case "favourites":
		return recipe.Favourite
	case "under-30":
		return recipe.TimeMinutes > 0 && recipe.TimeMinutes < 30
	case "30-60":
		return recipe.TimeMinutes >= 30 && recipe.TimeMinutes <= 60
	case "over-60":
		return recipe.TimeMinutes > 60
	default:
		return true
	}
}

func (a *App) setRecipeFavouriteHandler(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid favourite form", http.StatusBadRequest)
		return
	}
	value := r.PostForm.Get("favourite")
	if value != "0" && value != "1" {
		http.Error(w, "invalid favourite value", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	if err := a.repo.SetRecipeFavourite(r.Context(), id, value == "1"); err != nil {
		if errors.Is(err, db.ErrRecipeNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to save favourite", http.StatusInternalServerError)
		return
	}
	query := r.URL.Query()
	destination := "/"
	if query.Get("view") == "detail" {
		destination = "/recipes/" + url.PathEscape(id)
	} else if filter := currentRecipeFilter(query); filter == "favourites" {
		destination = "/?favourites=1"
	} else if filter != "" {
		destination = "/?time=" + filter
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (a *App) createRegularListHandler(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		a.redirectError(w, r, "invalid regular list form")
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	coverID := strings.TrimSpace(r.FormValue("cover"))
	cover := regularCoverFor(coverID)
	saveError := func(message string) {
		if currentTab(r) != "regular-add" {
			a.redirectError(w, r, message)
			return
		}
		a.renderIndex(w, indexData{
			ActiveTab: "regular-add", Error: message, PrefillName: name,
			regularCoverPicker: regularCoverPicker{SelectedCover: cover.ID},
			PrefillRows:        prefillIngredientRows(r.Form["regular_ingredient_name[]"], r.Form["regular_ingredient_measurement[]"]),
		})
	}
	if name == "" {
		saveError("regular list name is required")
		return
	}
	items := parseIngredientFieldsFromPrefix(r, "regular_")
	if len(items) == 0 {
		saveError("at least one item is required")
		return
	}
	if coverID != "" && coverID != cover.ID {
		saveError("choose one of the available cover images")
		return
	}

	if err := a.createRegularList(r.Context(), RegularList{Name: name, Items: items, Cover: cover.ID}); err != nil {
		saveError("failed to save regular list")
		return
	}
	a.redirectNotice(w, r, "regular list added")
}

func (a *App) deleteRegularListHandler(w http.ResponseWriter, r *http.Request) {
	listID := r.PathValue("id")
	if listID == "" {
		http.NotFound(w, r)
		return
	}

	deleted, err := a.softDeleteRegularListByID(r.Context(), listID)
	if err != nil {
		a.redirectError(w, r, "failed to delete regular list")
		return
	}
	if !deleted {
		a.redirectError(w, r, "regular list not found")
		return
	}
	a.redirectNotice(w, r, "regular list archived")
}

func (a *App) saveRegularItemsHandler(w http.ResponseWriter, r *http.Request) {
	listID := r.PathValue("id")
	if listID == "" {
		http.NotFound(w, r)
		return
	}
	detailPath := "/regular-lists/" + url.PathEscape(listID)
	if err := r.ParseForm(); err != nil {
		redirectResult(w, r, detailPath, "error", "invalid item form")
		return
	}

	items := parseIngredientTextFields(r.Form["item_text[]"])
	if len(items) == 0 {
		redirectResult(w, r, detailPath, "error", "at least one item is required")
		return
	}
	coverID := strings.TrimSpace(r.PostForm.Get("cover"))
	if coverID != "" && regularCoverFor(coverID).ID != coverID {
		redirectResult(w, r, detailPath, "error", "choose one of the available cover images")
		return
	}
	if err := a.updateRegularList(r.Context(), listID, items, coverID); err != nil {
		redirectResult(w, r, detailPath, "error", "failed to save regular list items")
		return
	}
	notice := "regular list items saved"
	if coverID != "" {
		notice = "regular list saved"
	}
	redirectResult(w, r, detailPath, "notice", notice)
}

func (a *App) pushRegularListHandler(w http.ResponseWriter, r *http.Request) {
	listID := r.PathValue("id")
	if listID == "" {
		http.NotFound(w, r)
		return
	}
	detailPath := "/regular-lists/" + url.PathEscape(listID)
	if err := r.ParseForm(); err != nil {
		redirectResult(w, r, detailPath, "error", "invalid push request")
		return
	}

	selectionMode := strings.TrimSpace(r.FormValue("selection_mode")) == "1"
	selectedIndexes, err := parseSelectedIngredientIndexes(r.Form["item_idx[]"])
	if err != nil {
		redirectResult(w, r, detailPath, "error", "invalid item selection")
		return
	}

	if err := a.PushRegularListToTodoist(r.Context(), listID, selectedIndexes, selectionMode); err != nil {
		redirectResult(w, r, detailPath, "error", err.Error())
		return
	}
	redirectResult(w, r, detailPath, "notice", "items sent to Todoist")
}

func currentTab(r *http.Request) string {
	switch tab := strings.TrimSpace(r.URL.Query().Get("tab")); tab {
	case "regular", "regular-add", "import", "add":
		return tab
	default:
		return "recipes"
	}
}

func (a *App) createRecipeHandler(w http.ResponseWriter, r *http.Request) {
	tab := currentTab(r)
	fromRecipeForm := tab == "add" || tab == "import"
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		if fromRecipeForm {
			a.renderIndex(w, indexData{ActiveTab: tab, Error: "invalid multipart form"})
			return
		}
		a.redirectError(w, r, "invalid multipart form")
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	sourceURL := strings.TrimSpace(r.FormValue("source_url"))
	importedImageURL := strings.TrimSpace(r.FormValue("imported_image_url"))
	method := parseMethodFields(r.Form["method_step[]"])
	timeInput := strings.TrimSpace(r.FormValue("time_minutes"))
	saveError := func(message string) {
		if !fromRecipeForm {
			a.redirectError(w, r, message)
			return
		}

		data := indexData{
			ActiveTab: tab, Error: message, ReviewImport: tab == "import", ImportURL: sourceURL,
			PrefillName: name, PrefillSourceURL: sourceURL, PrefillImageURL: importedImageURL, PrefillMethod: method,
			PrefillTime: timeInput,
		}
		data.PrefillRows = prefillIngredientRows(r.Form["ingredient_name[]"], r.Form["ingredient_measurement[]"])
		a.renderIndex(w, data)
	}
	timeMinutes, err := parseRecipeTime(timeInput)
	if err != nil {
		saveError(err.Error())
		return
	}
	if sourceURL != "" {
		u, err := url.Parse(sourceURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			saveError("source URL must be a valid absolute URL")
			return
		}
	}
	if importedImageURL != "" {
		u, err := url.Parse(importedImageURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			saveError("imported image URL must be a valid absolute URL")
			return
		}
	}
	ingredients := parseIngredientFields(r)
	if name == "" {
		saveError("recipe name is required")
		return
	}
	if len(ingredients) == 0 {
		saveError("at least one ingredient is required")
		return
	}

	imgPath := ""
	file, header, err := r.FormFile("photo")
	if err != nil {
		if !errors.Is(err, http.ErrMissingFile) {
			saveError("failed to read uploaded image")
			return
		}
		if importedImageURL != "" {
			imgPath, err = a.saveImportedImage(importedImageURL)
			if err != nil {
				saveError("failed to fetch imported image")
				return
			}
		}
	} else {
		defer file.Close()
		imgPath, err = a.saveUploadedFile(file, header)
		if err != nil {
			saveError("failed to save image")
			return
		}
	}

	recipeID := makeRecipeID(name)

	recipe := Recipe{
		ID:          recipeID,
		Name:        name,
		ImagePath:   imgPath,
		SourceURL:   sourceURL,
		Ingredients: ingredients,
		Method:      method,
		TimeMinutes: timeMinutes,
	}

	inserted, err := a.insertRecipe(r.Context(), recipe)
	if err != nil {
		saveError("failed to save recipe")
		return
	}
	if !inserted {
		recipe.ID = fmt.Sprintf("%s_%d", recipeID, time.Now().UnixNano())
		inserted, err = a.insertRecipe(r.Context(), recipe)
		if err != nil || !inserted {
			saveError("failed to save recipe")
			return
		}
	}

	a.redirectNotice(w, r, "recipe added")
}

func (a *App) restoreRecipeHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	restored, err := a.restoreRecipeByID(r.Context(), recipeID)
	if err != nil {
		a.redirectError(w, r, "failed to restore recipe")
		return
	}
	if !restored {
		a.redirectError(w, r, "recipe not found")
		return
	}
	a.redirectNotice(w, r, "recipe restored")
}

func (a *App) pushHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	detailPath := "/recipes/" + url.PathEscape(recipeID)
	if err := r.ParseForm(); err != nil {
		redirectResult(w, r, detailPath, "error", "invalid push request")
		return
	}

	selectionMode := strings.TrimSpace(r.FormValue("selection_mode")) == "1"
	selectedIndexes, err := parseSelectedIngredientIndexes(r.Form["ingredient_idx[]"])
	if err != nil {
		redirectResult(w, r, detailPath, "error", "invalid ingredient selection")
		return
	}

	if err := a.PushToTodoist(r.Context(), recipeID, selectedIndexes, selectionMode); err != nil {
		redirectResult(w, r, detailPath, "error", err.Error())
		return
	}
	redirectResult(w, r, detailPath, "notice", "ingredients sent to Todoist")
}

func (a *App) deleteRecipeHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}

	deleted, err := a.softDeleteRecipeByID(r.Context(), recipeID)
	if err != nil {
		a.redirectError(w, r, "failed to delete recipe")
		return
	}
	if !deleted {
		a.redirectError(w, r, "recipe not found")
		return
	}

	a.redirectNotice(w, r, "recipe archived")
}

func (a *App) addIngredientHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.redirectError(w, r, "invalid ingredient form")
		return
	}

	name := strings.TrimSpace(r.FormValue("ingredient_name"))
	measurement := strings.TrimSpace(r.FormValue("ingredient_measurement"))
	if name == "" {
		a.redirectError(w, r, "ingredient name is required")
		return
	}

	ingredient := name
	if measurement != "" {
		ingredient += " " + measurement
	}

	if err := a.appendIngredientToRecipe(r.Context(), recipeID, ingredient); err != nil {
		a.redirectError(w, r, "failed to add ingredient")
		return
	}

	a.redirectNotice(w, r, "ingredient added")
}

func (a *App) removeIngredientHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.redirectError(w, r, "invalid ingredient form")
		return
	}

	rawIndex := strings.TrimSpace(r.FormValue("ingredient_idx"))
	idx, err := strconv.Atoi(rawIndex)
	if err != nil {
		a.redirectError(w, r, "invalid ingredient")
		return
	}

	removed, err := a.removeIngredientFromRecipe(r.Context(), recipeID, idx)
	if err != nil {
		a.redirectError(w, r, "failed to remove ingredient")
		return
	}
	if !removed {
		a.redirectError(w, r, "ingredient not found")
		return
	}

	a.redirectNotice(w, r, "ingredient removed")
}

func (a *App) updateIngredientHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.redirectError(w, r, "invalid ingredient form")
		return
	}

	rawIndex := strings.TrimSpace(r.FormValue("ingredient_idx"))
	idx, err := strconv.Atoi(rawIndex)
	if err != nil {
		a.redirectError(w, r, "invalid ingredient")
		return
	}

	name := strings.TrimSpace(r.FormValue("ingredient_name"))
	measurement := strings.TrimSpace(r.FormValue("ingredient_measurement"))
	if name == "" {
		a.redirectError(w, r, "ingredient is required")
		return
	}

	ingredient := name
	if measurement != "" {
		ingredient += " " + measurement
	}

	updated, err := a.updateIngredientInRecipe(r.Context(), recipeID, idx, ingredient)
	if err != nil {
		a.redirectError(w, r, "failed to update ingredient")
		return
	}
	if !updated {
		a.redirectError(w, r, "ingredient not found")
		return
	}

	a.redirectNotice(w, r, "ingredient updated")
}

func (a *App) saveIngredientsHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.redirectError(w, r, "invalid ingredient form")
		return
	}

	ingredients := parseIngredientTextFields(r.Form["ingredient_text[]"])
	methodValues, methodSubmitted := r.Form["method_step[]"]
	var method []string
	if methodSubmitted {
		method = parseMethodFields(methodValues)
	}
	if len(ingredients) == 0 {
		a.redirectError(w, r, "at least one ingredient is required")
		return
	}
	var timeMinutes *int
	if r.PostForm.Has("time_minutes") {
		minutes, err := parseRecipeTime(r.PostForm.Get("time_minutes"))
		if err != nil {
			a.redirectError(w, r, err.Error())
			return
		}
		timeMinutes = &minutes
	}

	if err := a.updateRecipeDetails(r.Context(), recipeID, ingredients, method, timeMinutes); err != nil {
		a.redirectError(w, r, "failed to save recipe")
		return
	}

	a.redirectNotice(w, r, "recipe saved")
}

func (a *App) updateRecipePhotoHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		a.redirectError(w, r, "invalid photo upload form")
		return
	}

	recipe, err := a.getRecipeByID(r.Context(), recipeID)
	if err != nil {
		a.redirectError(w, r, "recipe not found")
		return
	}

	file, header, err := r.FormFile("photo")
	if err != nil {
		a.redirectError(w, r, "photo file is required")
		return
	}
	defer file.Close()

	newPath, err := a.saveUploadedFile(file, header)
	if err != nil {
		a.redirectError(w, r, "failed to save image")
		return
	}

	if err := a.updateRecipeImagePath(r.Context(), recipeID, newPath); err != nil {
		_ = a.deleteUploadedFile(newPath)
		a.redirectError(w, r, "failed to update recipe photo")
		return
	}

	if recipe.ImagePath != "" && recipe.ImagePath != newPath {
		_ = a.deleteUploadedFile(recipe.ImagePath)
	}

	a.redirectNotice(w, r, "recipe photo updated")
}

func (a *App) removeRecipePhotoHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}

	recipe, err := a.getRecipeByID(r.Context(), recipeID)
	if err != nil {
		a.redirectError(w, r, "recipe not found")
		return
	}

	if recipe.ImagePath == "" {
		a.redirectNotice(w, r, "recipe has no photo")
		return
	}

	if err := a.updateRecipeImagePath(r.Context(), recipeID, ""); err != nil {
		a.redirectError(w, r, "failed to remove recipe photo")
		return
	}

	_ = a.deleteUploadedFile(recipe.ImagePath)
	a.redirectNotice(w, r, "recipe photo removed")
}

func (a *App) scanHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}

	if err := a.PushToTodoist(r.Context(), recipeID, nil, false); err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body><h1>Failed</h1><p>" + template.HTMLEscapeString(err.Error()) + "</p></body></html>"))
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte("<html><body><h1>Success</h1><p>Ingredients were pushed to Todoist.</p></body></html>"))
}

func (a *App) qrHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}

	exists, err := a.recipeExists(r.Context(), recipeID)
	if err != nil {
		http.Error(w, "failed to load recipes", http.StatusInternalServerError)
		return
	}
	if !exists {
		http.NotFound(w, r)
		return
	}

	target := fmt.Sprintf("%s/scan/%s", strings.TrimSuffix(a.externalBaseURL(r), "/"), recipeID)
	png, err := qrcode.Encode(target, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, "failed to generate qr", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(png)
}

func (a *App) recipePageHandler(w http.ResponseWriter, r *http.Request) {
	recipe, err := a.getRecipeByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, db.ErrRecipeNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load recipe", http.StatusInternalServerError)
		return
	}

	a.renderDetail(w, "recipe.html", struct {
		Recipe
		pageStatus
	}{recipe, detailStatus(r)})
}

func (a *App) regularListPageHandler(w http.ResponseWriter, r *http.Request) {
	list, err := a.getRegularListByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, db.ErrRegularListNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load regular list", http.StatusInternalServerError)
		return
	}

	cover := regularCoverFor(list.Cover)
	a.renderDetail(w, "regular-list.html", struct {
		RegularList
		pageStatus
		regularCoverPicker
		CoverPath string
		Editing   bool
	}{
		RegularList:        list,
		pageStatus:         detailStatus(r),
		regularCoverPicker: regularCoverPicker{RegularCovers: regularCovers, SelectedCover: cover.ID},
		CoverPath:          cover.Path,
		Editing:            r.URL.Query().Get("edit") == "1",
	})
}

type pageStatus struct {
	Error  string
	Notice string
}

func detailStatus(r *http.Request) pageStatus {
	query := r.URL.Query()
	return pageStatus{Error: query.Get("error"), Notice: query.Get("notice")}
}

func (a *App) renderDetail(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "template render failed", http.StatusInternalServerError)
	}
}

func (a *App) qrPageHandler(w http.ResponseWriter, r *http.Request) {
	recipeID := r.PathValue("id")
	if recipeID == "" {
		http.NotFound(w, r)
		return
	}

	recipe, err := a.getRecipeByID(r.Context(), recipeID)
	if err != nil {
		if errors.Is(err, db.ErrRecipeNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load recipe", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "qr.html", recipe); err != nil {
		http.Error(w, "template render failed", http.StatusInternalServerError)
	}
}
