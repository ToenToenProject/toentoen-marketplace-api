package main

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"
)

type androidAssetLinkTarget struct {
	Namespace             string   `json:"namespace"`
	PackageName           string   `json:"package_name"`
	Sha256CertFingerprints []string `json:"sha256_cert_fingerprints"`
}

type androidAssetLink struct {
	Relation []string               `json:"relation"`
	Target   androidAssetLinkTarget `json:"target"`
}

type appleAppLinkDetail struct {
	AppID string   `json:"appID"`
	Paths []string `json:"paths"`
}

type appleAppSiteAssociation struct {
	AppLinks struct {
		Apps    []string             `json:"apps"`
		Details []appleAppLinkDetail `json:"details"`
	} `json:"applinks"`
}

func splitCommaEnv(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func registerDeepLinkRoutes(app *fiber.App) {
	app.Get("/.well-known/assetlinks.json", func(c *fiber.Ctx) error {
		packageName := strings.TrimSpace(os.Getenv("ANDROID_PACKAGE_NAME"))
		if packageName == "" {
			packageName = "com.toentoen.customer"
		}
		fingerprints := splitCommaEnv("ANDROID_SHA256_FINGERPRINTS")

		payload := []androidAssetLink{
			{
				Relation: []string{"delegate_permission/common.handle_all_urls"},
				Target: androidAssetLinkTarget{
					Namespace:             "android_app",
					PackageName:           packageName,
					Sha256CertFingerprints: fingerprints,
				},
			},
		}

		c.Set("Content-Type", "application/json; charset=utf-8")
		c.Set("Cache-Control", "public, max-age=300")
		return c.Status(fiber.StatusOK).JSON(payload)
	})

	app.Get("/.well-known/apple-app-site-association", func(c *fiber.Ctx) error {
		appIDs := splitCommaEnv("IOS_APP_ID")
		details := make([]appleAppLinkDetail, 0, len(appIDs))
		for _, appID := range appIDs {
			details = append(details, appleAppLinkDetail{
				AppID: appID,
				Paths: []string{"/post/*"},
			})
		}

		var payload appleAppSiteAssociation
		payload.AppLinks.Apps = []string{}
		payload.AppLinks.Details = details

		c.Set("Content-Type", "application/json; charset=utf-8")
		c.Set("Cache-Control", "public, max-age=300")
		return c.Status(fiber.StatusOK).JSON(payload)
	})

	app.Get("/post/:post_id", func(c *fiber.Ctx) error {
		postID := strings.TrimSpace(c.Params("post_id"))
		businessID := strings.TrimSpace(c.Query("business_id"))

		deepLink := "toentoen://post/" + url.PathEscape(postID)
		if businessID != "" {
			deepLink += "?business_id=" + url.QueryEscape(businessID)
		}

		playStoreURL := strings.TrimSpace(os.Getenv("PLAY_STORE_URL"))
		if playStoreURL == "" {
			playStoreURL = "https://play.google.com/store/apps/details?id=com.toentoen.customer"
		}
		appStoreURL := strings.TrimSpace(os.Getenv("APP_STORE_URL"))

		appStoreBtn := ""
		if appStoreURL != "" {
			appStoreBtn = fmt.Sprintf(`<a class="btn btn-secondary" href="%s">Download di App Store</a>`, html.EscapeString(appStoreURL))
		}

		pageHTML := fmt.Sprintf(`<!doctype html>
<html lang="id">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Buka Postingan di ToenToen</title>
  <style>
    body { font-family: system-ui, -apple-system, sans-serif; background: #f8fafc; color: #0f172a; margin: 0; padding: 24px; display: flex; min-height: 100vh; align-items: center; justify-content: center; box-sizing: border-box; }
    .card { background: #fff; border-radius: 16px; padding: 28px 24px; max-width: 400px; width: 100%%; box-shadow: 0 10px 30px rgba(15,23,42,0.08); text-align: center; }
    h1 { font-size: 20px; margin: 0 0 8px; }
    p { font-size: 14px; color: #475569; margin: 0 0 20px; line-height: 1.5; }
    .btn { display: block; width: 100%%; box-sizing: border-box; padding: 12px 16px; border-radius: 10px; text-decoration: none; font-weight: 600; font-size: 14px; margin-bottom: 10px; }
    .btn-primary { background: #16a34a; color: #fff; }
    .btn-secondary { background: #f1f5f9; color: #0f172a; }
  </style>
</head>
<body>
  <div class="card">
    <h1>Buka di Aplikasi ToenToen</h1>
    <p>Jika aplikasi ToenToen sudah terpasang, ketuk tombol di bawah untuk melihat postingan ini.</p>
    <a class="btn btn-primary" href="%s">Buka Aplikasi ToenToen</a>
    <a class="btn btn-secondary" href="%s">Download di Google Play</a>
    %s
  </div>
  <script>
    setTimeout(function() { window.location.href = %q; }, 150);
  </script>
</body>
</html>`,
			html.EscapeString(deepLink),
			html.EscapeString(playStoreURL),
			appStoreBtn,
			deepLink,
		)

		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.Status(fiber.StatusOK).SendString(pageHTML)
	})
}
