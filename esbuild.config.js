const esbuild = require("esbuild");

const isWatch = process.argv.includes("--watch");

const options = {
  entryPoints: ["internal/apps/assets/js/*.js"],
  bundle: true,
  outdir: "static/js",
  minify: !isWatch,
  sourcemap: isWatch,
  target: ["es2020"],
  format: "esm",
  splitting: true,
};

if (isWatch) {
  esbuild.context(options).then((ctx) => {
    ctx.watch();
    console.log("esbuild: watching for changes...");
  });
} else {
  esbuild.build(options).then(() => {
    console.log("esbuild: build complete");
  });
}
