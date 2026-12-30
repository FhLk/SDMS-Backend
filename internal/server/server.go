// Package server configures the Fiber application and registers HTTP routes.
package server

import (
	"github.com/FhLk/SDMS-Backend/internal/authorization"
	"github.com/FhLk/SDMS-Backend/internal/upload"
	"github.com/gofiber/fiber/v3"
	recoverer "github.com/gofiber/fiber/v3/middleware/recover"
)

type healthResponse struct {
	Status string `json:"status"`
}

// New builds the Fiber application with middleware and all API routes.
func New(dependencies ...Dependencies) *fiber.App {
	var deps Dependencies
	if len(dependencies) > 0 {
		deps = dependencies[0]
	}

	// A single global error handler guarantees that route, middleware, and
	// application errors all use the same JSON response shape.
	app := fiber.New(fiber.Config{
		ErrorHandler: handleError,
		// เผื่อ overhead ของ multipart 2 MiB ขณะที่ service จำกัดตัวไฟล์จริงที่ 50 MiB.
		BodyLimit: int(upload.MaxFileSize + 2*1024*1024),
	})

	// Fiber does not recover panics by default. Register recovery before routes
	// so unexpected panics are forwarded to handleError as a JSON 500 response.
	app.Use(recoverer.New())
	// Serve the embedded OpenAPI contract and its Swagger UI before the API
	// group. The middleware handles only /api/docs and /api/openapi.yaml, then
	// forwards every other request to the normal route tree.
	app.Use(swaggerDocumentation())

	// Grouping under /api keeps the public API prefix in one place.
	api := app.Group("/api")
	api.Get("/health", health)

	auth := authHandler{service: deps.Auth, config: deps.AuthConfig}
	authRoutes := api.Group("/auth")
	authRoutes.Post("/login", auth.loginIPLimiter(), auth.login)
	authRoutes.Post("/logout", auth.logout)
	// /me เป็น protected route แรกที่ใช้ middleware กลาง โดย middleware จะ
	// ตรวจ session และส่ง profile ต่อให้ handler ผ่าน request context.
	api.Get("/me", auth.authenticate, auth.me)
	self := selfHandler{service: deps.AccountSelf, auth: auth}
	api.Patch("/me", auth.authenticate, self.update)
	avatars := avatarHandler{service: deps.Avatars, cookieName: deps.AuthConfig.CookieName}
	api.Put("/me/avatar", auth.authenticate, avatars.update)
	api.Get("/me/avatar", auth.authenticate, avatars.get)
	api.Delete("/me/avatar", auth.authenticate, avatars.update)
	api.Post("/me/password", auth.authenticate, self.password)
	teacher := teacherHandler{drafts: deps.Drafts, notifications: deps.Notifications}
	api.Get("/me/notifications", auth.authenticate, teacher.listNotifications)
	api.Post("/me/notifications/:notification_id/read", auth.authenticate, teacher.readNotification)
	api.Get("/topics/:topic_id/my-draft", auth.authenticate, teacher.draft)
	api.Put("/topics/:topic_id/my-draft", auth.authenticate, teacher.draft)
	api.Delete("/topics/:topic_id/my-draft", auth.authenticate, teacher.draft)
	users := adminUserHandler{service: deps.UserAdmin}
	organization := adminOrganizationHandler{service: deps.OrganizationAdmin}
	api.Get("/users", auth.authenticate, users.listDirectory)
	api.Get("/users/:user_id/avatar", auth.authenticate, avatars.get)
	api.Get("/years", auth.authenticate, organization.listPublicAcademicYears)
	topics := topicHandler{service: deps.Topics}
	api.Post("/topics", auth.authenticate, topics.create)
	api.Patch("/topics/:topic_id", auth.authenticate, topics.update)
	api.Post("/topics/:topic_id/close", auth.authenticate, topics.close)
	api.Post("/topics/:topic_id/reopen", auth.authenticate, topics.reopen)
	api.Delete("/topics/:topic_id", auth.authenticate, topics.delete)
	api.Get("/divisions", auth.authenticate, topics.listDivisions)
	api.Get("/divisions/:code/topics", auth.authenticate, topics.listDivisionTopics)
	uploads := uploadHandler{service: deps.Uploads}
	api.Post("/uploads", auth.authenticate, uploads.create)
	api.Delete("/uploads/:file_id", auth.authenticate, uploads.delete)
	api.Get("/files/:file_id", auth.authenticate, uploads.download)
	submissions := submissionHandler{service: deps.Submissions}
	api.Get("/me/pending", auth.authenticate, submissions.listPending)
	api.Get("/topics/:topic_id", auth.authenticate, submissions.listTopicTable)
	api.Get("/topics/:topic_id/my-submission", auth.authenticate, submissions.getMine)
	api.Put("/topics/:topic_id/my-submission", auth.authenticate, submissions.upsert)
	api.Get("/topics/:topic_id/pending-names", auth.authenticate, submissions.listPendingNames)
	home := homeHandler{service: deps.Home}
	api.Get("/home", auth.authenticate, home.get)
	api.Get("/divisions/:code/stats", auth.authenticate, home.divisionStats)
	division := divisionHandler{monitoring: deps.DivisionMonitoring, reports: deps.DivisionReports}
	api.Get("/divisions/:code/dashboard", auth.authenticate, division.dashboard)
	api.Get("/divisions/:code/audit-logs", auth.authenticate, division.auditLogs)
	api.Get("/divisions/:code/reports", auth.authenticate, division.report)
	api.Get("/divisions/:code/reports/export", auth.authenticate, division.export)
	portfolio := portfolioHandler{service: deps.Portfolio}
	api.Get("/me/submissions", auth.authenticate, portfolio.list)
	api.Get("/me/files.zip", auth.authenticate, portfolio.downloadArchive)
	search := searchHandler{service: deps.Search}
	api.Get("/search", auth.authenticate, search.search)
	reports := executiveHandler{service: deps.ExecutiveReports}
	executiveRoutes := api.Group("/executive", auth.authenticate, requirePermission(authorization.CanViewExecutiveReports))
	executiveRoutes.Get("/reports", reports.report)
	executiveRoutes.Get("/reports/export", reports.export)

	// ทุก route ใต้ /admin ใช้ authentication และ policy แอดมินชุดเดียวกัน
	// จึงไม่ต้องตรวจบทบาทแอดมินซ้ำในแต่ละ handler.
	adminRoutes := api.Group("/admin", auth.authenticate, requirePermission(authorization.CanManageUsers))
	insights := adminInsightsHandler{service: deps.AdminInsights}
	adminRoutes.Get("/overview", insights.overview)
	adminRoutes.Get("/audit-logs", insights.auditLogs)
	adminRoutes.Get("/users", users.list)
	adminRoutes.Post("/users", users.create)
	adminRoutes.Post("/users/import", users.importUsers)
	adminRoutes.Get("/users/import/template.csv", users.downloadCSVImportTemplate)
	adminRoutes.Get("/users/import/template.xlsx", users.downloadXLSXImportTemplate)
	adminRoutes.Patch("/users/:user_id", users.update)
	adminRoutes.Post("/users/:user_id/password", users.resetPassword)
	adminRoutes.Get("/divisions", organization.listDivisions)
	adminRoutes.Put("/divisions/:code/head", organization.setDivisionHead)
	adminRoutes.Get("/years", organization.listAcademicYears)
	adminRoutes.Post("/years", organization.createAcademicYear)
	adminRoutes.Post("/years/:year/current", organization.setCurrentAcademicYear)

	return app
}

// health is a lightweight liveness endpoint. Database reachability is already
// enforced during startup, so a running process can answer this without a query.
func health(c fiber.Ctx) error {
	return ResponseSuccess(c, healthResponse{Status: "ok"})
}
