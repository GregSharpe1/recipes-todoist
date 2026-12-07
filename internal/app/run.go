package app

import (
	"context"
	"flag"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"todoist-recipes/importers"
	"todoist-recipes/internal/db"
)

func Run() error {
	addrFlag := flag.String("addr", ":8080", "HTTP listen address")
	baseURLFlag := flag.String("base-url", "", "Public base URL used in QR codes (e.g. http://192.168.1.20:8080)")
	localIPFlag := flag.String("local-ip", "", "IP/host for QR codes (e.g. 192.168.1.20 or 192.168.1.20:8080)")
	todoistProjectFlag := flag.String("todoist-project", "", "Todoist project ID used when creating tasks")
	flag.Parse()

	if err := os.MkdirAll("uploads", 0o755); err != nil {
		return err
	}

	dbConn, err := db.OpenFromEnv()
	if err != nil {
		return err
	}
	defer dbConn.Close()

	migrateCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.EnsureSchema(migrateCtx, dbConn); err != nil {
		return err
	}

	app := &App{
		uploadDir:   "uploads",
		tmpl:        template.Must(template.ParseFiles("templates/index.html", "templates/recipe.html", "templates/regular-list.html", "templates/regular-cover-picker.html", "templates/qr.html")),
		httpClient:  http.DefaultClient,
		baseURL:     resolveBaseURL(*baseURLFlag, *localIPFlag, *addrFlag),
		projectID:   resolveTodoistProjectID(*todoistProjectFlag),
		sectionName: strings.TrimSpace(os.Getenv("TODOIST_SECTION_NAME")),
		apiBaseURL:  resolveTodoistAPIBaseURL(),
		repo:        db.NewRepository(dbConn),
		importerRegistry: importers.NewRegistry(
			importers.NewGoustoImporter(http.DefaultClient),
			importers.NewBBCGoodFoodImporter(http.DefaultClient),
			importers.NewBBCFoodImporter(nil),
		),
	}

	server := &http.Server{
		Addr:    *addrFlag,
		Handler: app.routes(),
	}

	log.Printf("server running at %s", *addrFlag)
	if app.baseURL != "" {
		log.Printf("QR base URL: %s", app.baseURL)
	}
	if app.projectID != "" {
		log.Printf("Todoist project ID: %s", app.projectID)
		if err := app.validateTodoistProject(); err != nil {
			return err
		}
		log.Printf("Todoist project validated successfully")
	}
	return server.ListenAndServe()
}

func (app *App) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.HandlerFunc(app.indexHandler))
	mux.Handle("POST /api/import", http.HandlerFunc(app.importRecipeHandler))
	mux.Handle("POST /api/recipes", http.HandlerFunc(app.createRecipeHandler))
	mux.Handle("POST /api/regular-lists", http.HandlerFunc(app.createRegularListHandler))
	mux.Handle("POST /api/recipes/{id}/delete", http.HandlerFunc(app.deleteRecipeHandler))
	mux.Handle("POST /api/recipes/{id}/restore", http.HandlerFunc(app.restoreRecipeHandler))
	mux.Handle("POST /api/recipes/{id}/favourite", http.HandlerFunc(app.setRecipeFavouriteHandler))
	mux.Handle("POST /api/regular-lists/{id}/delete", http.HandlerFunc(app.deleteRegularListHandler))
	mux.Handle("POST /api/recipes/{id}/photo", http.HandlerFunc(app.updateRecipePhotoHandler))
	mux.Handle("POST /api/recipes/{id}/photo/remove", http.HandlerFunc(app.removeRecipePhotoHandler))
	mux.Handle("POST /api/recipes/{id}/ingredients/add", http.HandlerFunc(app.addIngredientHandler))
	mux.Handle("POST /api/recipes/{id}/ingredients/remove", http.HandlerFunc(app.removeIngredientHandler))
	mux.Handle("POST /api/recipes/{id}/ingredients/update", http.HandlerFunc(app.updateIngredientHandler))
	mux.Handle("POST /api/recipes/{id}/ingredients/save", http.HandlerFunc(app.saveIngredientsHandler))
	mux.Handle("POST /api/push/{id}", http.HandlerFunc(app.pushHandler))
	mux.Handle("POST /api/regular-lists/{id}/items/save", http.HandlerFunc(app.saveRegularItemsHandler))
	mux.Handle("POST /api/push/regular/{id}", http.HandlerFunc(app.pushRegularListHandler))
	mux.Handle("GET /scan/{id}", http.HandlerFunc(app.scanHandler))
	mux.Handle("GET /recipes/{id}", http.HandlerFunc(app.recipePageHandler))
	mux.Handle("GET /regular-lists/{id}", http.HandlerFunc(app.regularListPageHandler))
	mux.Handle("GET /recipes/{id}/qr", http.HandlerFunc(app.qrPageHandler))
	mux.Handle("GET /qr/{id}", http.HandlerFunc(app.qrHandler))
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	mux.Handle("GET /uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir(app.uploadDir))))

	return mux
}
