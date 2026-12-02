import { extensionFromFilename, EXT_MIME } from "./mime";

export type ContentFormat = "plain" | "markdown" | "html" | "code" | "data";

export const CONTENT_FORMATS: ContentFormat[] = [
  "plain",
  "markdown",
  "html",
  "code",
  "data",
];

const EXT_FORMAT: Record<string, ContentFormat> = {
  txt: "plain",
  md: "markdown",
  markdown: "markdown",
  html: "html",
  htm: "html",
  json: "data",
  yaml: "data",
  yml: "data",
  toml: "data",
  js: "code",
  mjs: "code",
  jsx: "code",
  ts: "code",
  tsx: "code",
  go: "code",
  py: "code",
  rs: "code",
  java: "code",
  c: "code",
  h: "code",
  cpp: "code",
  cc: "code",
  cxx: "code",
  "c++": "code",
  hpp: "code",
  hh: "code",
  hxx: "code",
  cs: "code",
  kt: "code",
  kts: "code",
  swift: "code",
  rb: "code",
  php: "code",
  lua: "code",
  scala: "code",
  dart: "code",
  sql: "code",
  r: "code",
  pl: "code",
  pm: "code",
  zig: "code",
  sh: "code",
  bash: "code",
};

const MIME_FORMAT: Record<string, ContentFormat> = {
  "text/plain": "plain",
  "text/markdown": "markdown",
  "text/x-markdown": "markdown",
  "text/html": "html",
  "application/xhtml+xml": "html",
  "application/json": "data",
  "application/x-yaml": "data",
  "application/yaml": "data",
  "application/x-toml": "data",
  "application/toml": "data",
  "application/javascript": "code",
  "application/typescript": "code",
  "application/x-go": "code",
  "application/x-python": "code",
  "application/x-rust": "code",
  "application/x-shellscript": "code",
  "application/x-php": "code",
  "application/sql": "code",
};

const FORMAT_LABEL: Record<ContentFormat, string> = {
  plain: "Plain text",
  markdown: "Markdown",
  html: "HTML",
  code: "Code",
  data: "Data (JSON/YAML/TOML)",
};

export function contentFormatLabel(cf: ContentFormat): string {
  return FORMAT_LABEL[cf] ?? cf;
}

export function contentFormatFromExtension(ext: string): ContentFormat {
  const key = ext.toLowerCase().replace(/^\./, "");
  return EXT_FORMAT[key] ?? "plain";
}

export function contentFormatFromMime(mime: string): ContentFormat {
  const base = mime.split(";")[0]?.trim().toLowerCase() ?? "";
  if (MIME_FORMAT[base]) return MIME_FORMAT[base];
  if (base.startsWith("text/x-")) return "code";
  return "plain";
}

export function resolveContentFormat(opts: {
  ext?: string;
  mime?: string;
  override?: ContentFormat | "";
}): ContentFormat {
  if (opts.override && CONTENT_FORMATS.includes(opts.override)) {
    return opts.override;
  }
  const ext = opts.ext?.toLowerCase().replace(/^\./, "") ?? "";
  if (ext) return contentFormatFromExtension(ext);
  if (opts.mime) return contentFormatFromMime(opts.mime);
  return "plain";
}

export function mimeForFormat(cf: ContentFormat, ext?: string): string {
  const key = ext?.toLowerCase().replace(/^\./, "") ?? "";
  if (key && EXT_MIME[key]) return EXT_MIME[key];
  switch (cf) {
    case "markdown":
      return "text/markdown";
    case "html":
      return "text/html";
    case "data":
      return "application/json";
    case "code":
      return "text/plain";
    default:
      return "text/plain";
  }
}

export function formatFromPath(path: string): ContentFormat {
  return contentFormatFromExtension(extensionFromFilename(path));
}
