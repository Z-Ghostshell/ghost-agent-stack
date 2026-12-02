/** Map file extension → MIME for GhostVault extractors. */
export const EXT_MIME: Record<string, string> = {
  txt: "text/plain",
  md: "text/markdown",
  markdown: "text/markdown",
  html: "text/html",
  htm: "text/html",
  json: "application/json",
  yaml: "application/x-yaml",
  yml: "application/x-yaml",
  toml: "application/toml",
  js: "application/javascript",
  mjs: "application/javascript",
  jsx: "application/javascript",
  ts: "application/typescript",
  tsx: "application/typescript",
  go: "application/x-go",
  py: "application/x-python",
  rs: "application/x-rust",
  java: "text/x-java-source",
  c: "text/x-c",
  h: "text/x-c",
  cpp: "text/x-c++src",
  cc: "text/x-c++src",
  cxx: "text/x-c++src",
  "c++": "text/x-c++src",
  hpp: "text/x-c++hdr",
  hh: "text/x-c++hdr",
  hxx: "text/x-c++hdr",
  cs: "text/x-csharp",
  kt: "text/x-kotlin",
  kts: "text/x-kotlin",
  swift: "text/x-swift",
  rb: "text/x-ruby",
  php: "application/x-php",
  lua: "text/x-lua",
  scala: "text/x-scala",
  dart: "text/x-dart",
  sql: "application/sql",
  r: "text/x-r",
  pl: "text/x-perl",
  pm: "text/x-perl",
  zig: "text/x-zig",
  sh: "application/x-shellscript",
  bash: "application/x-shellscript",
  css: "text/css",
  pdf: "application/pdf",
  epub: "application/epub+zip",
};

const EXT_LABEL: Record<string, string> = {
  txt: "Plain text",
  md: "Markdown",
  markdown: "Markdown",
  html: "HTML",
  htm: "HTML",
  json: "JSON",
  yaml: "YAML",
  yml: "YAML",
  toml: "TOML",
  js: "JavaScript",
  mjs: "JavaScript",
  jsx: "JavaScript",
  ts: "TypeScript",
  tsx: "TypeScript",
  go: "Go",
  py: "Python",
  rs: "Rust",
  java: "Java",
  c: "C",
  h: "C/C++ header",
  cpp: "C++",
  cc: "C++",
  cxx: "C++",
  "c++": "C++",
  hpp: "C++ header",
  hh: "C++ header",
  hxx: "C++ header",
  cs: "C#",
  kt: "Kotlin",
  kts: "Kotlin",
  swift: "Swift",
  rb: "Ruby",
  php: "PHP",
  lua: "Lua",
  scala: "Scala",
  dart: "Dart",
  sql: "SQL",
  r: "R",
  pl: "Perl",
  pm: "Perl",
  zig: "Zig",
  sh: "Shell",
  bash: "Shell",
  css: "CSS",
  pdf: "PDF",
  epub: "EPUB",
};

export const SUPPORTED_EXTENSIONS = Object.keys(EXT_MIME);

export const SUPPORTED_FILE_ACCEPT = [
  ".txt",
  ".md",
  ".markdown",
  ".html",
  ".htm",
  ".json",
  ".yaml",
  ".yml",
  ".toml",
  ".js",
  ".mjs",
  ".jsx",
  ".ts",
  ".tsx",
  ".go",
  ".py",
  ".rs",
  ".java",
  ".c",
  ".h",
  ".cpp",
  ".cc",
  ".cxx",
  ".hpp",
  ".hh",
  ".hxx",
  ".cs",
  ".kt",
  ".kts",
  ".swift",
  ".rb",
  ".php",
  ".lua",
  ".scala",
  ".dart",
  ".sql",
  ".r",
  ".pl",
  ".pm",
  ".zig",
  ".sh",
  ".bash",
  ".css",
  ".pdf",
  ".epub",
].join(",");

export const SUPPORTED_MIME_HINT =
  "text/plain, markdown, HTML, JSON/YAML/TOML, JS/TS, Python, Java, C/C++, Go, Rust, shell, and other code, CSS, PDF, EPUB";

export function extensionFromFilename(name: string): string {
  const dot = name.lastIndexOf(".");
  if (dot < 0) return "";
  return name.slice(dot + 1).toLowerCase();
}

export function isSupportedExtension(ext: string): boolean {
  return ext in EXT_MIME;
}

export function extensionLabel(ext: string): string {
  if (!ext) return "No extension";
  return EXT_LABEL[ext] ?? ext.toUpperCase();
}

export function mimeFromFilename(name: string): string {
  const ext = extensionFromFilename(name);
  if (!ext) return "text/plain";
  return EXT_MIME[ext] ?? "text/plain";
}

export function mimeFromFile(file: File): string {
  const fromType = file.type?.split(";")[0]?.trim();
  if (fromType) return fromType;
  return mimeFromFilename(file.name);
}

export function defaultPathFromFilename(name: string): string {
  const base = name.replace(/^.*[/\\]/, "").trim();
  return base || "paste.txt";
}
