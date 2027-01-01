// Tailwind CSS v4 uses CSS-first configuration via @theme directives in app.css.
// This file exists for tooling compatibility only (IDE plugins, content detection).
// See: internal/apps/assets/css/app.css for theme configuration.

/** @type {import('tailwindcss').Config} */
module.exports = {
  content: [
    "./internal/**/*.templ",
    "./internal/**/*.go",
    "./internal/apps/assets/js/**/*.js",
  ],
};
