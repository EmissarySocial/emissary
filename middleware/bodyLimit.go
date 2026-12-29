package middleware

import (
	"mime"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// bodyLimitText is the largest request body, except for file uploads. It matches net/http's own limit for forms.
const bodyLimitText = "10MiB"

// bodyLimitUpload is the largest multipart request, which may contain several audio or video files.
const bodyLimitUpload = "1GiB"

// BodyLimit returns a middleware that refuses a request body that is too large with a 413 Request Entity
// Too Large. File uploads have a limit of their own.
func BodyLimit() echo.MiddlewareFunc {
	return bodyLimit(bodyLimitText, bodyLimitUpload)
}

// bodyLimit returns the middleware for one pair of limits, which are sizes such as "10MiB"
func bodyLimit(text string, upload string) echo.MiddlewareFunc {

	limitText := middleware.BodyLimit(text)
	limitUpload := middleware.BodyLimit(upload)

	return func(next echo.HandlerFunc) echo.HandlerFunc {

		nextText := limitText(next)
		nextUpload := limitUpload(next)

		return func(ctx echo.Context) error {

			// net/http writes a multipart body's files to disk, so only a multipart body may be large
			if isMultipart(ctx) {
				return nextUpload(ctx)
			}

			return nextText(ctx)
		}
	}
}

// isMultipart returns TRUE if the request body is a form that may contain files
func isMultipart(ctx echo.Context) bool {

	mediaType, _, err := mime.ParseMediaType(ctx.Request().Header.Get(echo.HeaderContentType))

	if err != nil {
		return false
	}

	return mediaType == echo.MIMEMultipartForm
}
