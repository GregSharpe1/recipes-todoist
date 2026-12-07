package app

import (
	"html/template"
	"net/http"

	"todoist-recipes/importers"
	"todoist-recipes/internal/db"
)

type Recipe = db.Recipe
type RegularList = db.RegularList

type recipeCard struct {
	ID                   string
	Name                 string
	ImagePath            string
	SourceURL            string
	SourceLabel          string
	Ingredients          []string
	Method               []string
	TimeMinutes          int
	QRPath               string
	PushPath             string
	UpdatePhotoPath      string
	RemovePhotoPath      string
	AddIngredientPath    string
	RemoveIngredientPath string
	UpdateIngredientPath string
	SaveIngredientsPath  string
}

type regularListCard struct {
	ID        string
	Name      string
	CoverPath string
}

type indexData struct {
	Recipes          []recipeCard
	RegularLists     []regularListCard
	ActiveTab        string
	Error            string
	Notice           string
	Warnings         []string
	ReviewImport     bool
	PrefillName      string
	PrefillRows      []prefillRow
	PrefillMethod    []string
	PrefillTime      string
	PrefillSourceURL string
	PrefillImageURL  string
	ImportURL        string
	regularCoverPicker
}

type prefillRow struct {
	Name        string
	Measurement string
}

type App struct {
	uploadDir        string
	tmpl             *template.Template
	httpClient       *http.Client
	baseURL          string
	projectID        string
	sectionName      string
	apiBaseURL       string
	repo             *db.Repository
	importerRegistry *importers.Registry
}
