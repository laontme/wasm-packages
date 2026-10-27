use anydoc::{ConvertError, Format};
use std::io::{Read, Write};
use std::path::Path;
use std::process::ExitCode;

mod cwd_binding {
    wit_bindgen::generate!({path:"wit",world:"cwd",generate_all});
}

const HELP: &str = "anydoc — convert documents to Markdown
Usage: anydoc <file|-> [-f FORMAT] [-o FILE] [--ocr reject|hosted]

  -f, --format FORMAT   Explicit input format (required for CSV on stdin)
  -o, --output FILE     Write Markdown to a file instead of stdout
      --ocr reject      Local conversion only (default)
      --ocr hosted      On NeedsOcr, upload the entire PDF using WASI HTTP;
                        requires an explicit host network grant
      --api-url URL     Parse API origin (default https://api.firecrawl.dev)
  -h, --help            Show this help
      --version         Show version

Word, PowerPoint, Excel, OpenDocument, RTF, EPUB, CSV and text PDFs
convert locally. No OCR connection or network access is required.
API keys and endpoint configuration stay with the host, never in argv.
Exit: 0 success; 1 conversion/I/O; 2 usage; 3 OCR needed; 4 hosted OCR failed.
";

fn main() -> ExitCode {
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err((code, message)) => {
            eprintln!("anydoc: {message}");
            ExitCode::from(code)
        }
    }
}

fn run() -> Result<(), (u8, String)> {
    let mut args = std::env::args().skip(1);
    let mut input = None;
    let mut output = None;
    let mut format = None;
    let mut hosted = false;
    let mut api_url = "https://api.firecrawl.dev".to_string();
    let mut positional = false;
    while let Some(arg) = args.next() {
        if !positional {
            match arg.as_str() {
                "-h" | "--help" => {
                    print!("{HELP}");
                    return Ok(());
                }
                "--version" => {
                    println!("anydoc {} (Emmux WASI P2)", env!("CARGO_PKG_VERSION"));
                    return Ok(());
                }
                "--" => {
                    positional = true;
                    continue;
                }
                "-f" | "--format" => {
                    let value = args.next().ok_or((2, format!("{arg} requires a value")))?;
                    format = Some(
                        Format::from_extension(&value)
                            .ok_or((2, format!("unknown format: {value}")))?,
                    );
                    continue;
                }
                "-o" | "--output" => {
                    output = Some(args.next().ok_or((2, format!("{arg} requires a value")))?);
                    continue;
                }
                "--ocr" => {
                    hosted = match args.next().as_deref() {
                        Some("reject") => false,
                        Some("hosted") => true,
                        _ => return Err((2, "--ocr requires reject or hosted".into())),
                    };
                    continue;
                }
                "--api-url" => {
                    api_url = args
                        .next()
                        .ok_or((2, "--api-url requires a value".into()))?;
                    if !(api_url.starts_with("https://") || api_url.starts_with("http://")) {
                        return Err((2, "--api-url requires an HTTP(S) origin".into()));
                    }
                    continue;
                }
                option if option.starts_with('-') && option != "-" => {
                    return Err((2, format!("unknown option: {option}")));
                }
                _ => {}
            }
        }
        if input.replace(arg).is_some() {
            return Err((2, "expected exactly one input".into()));
        }
    }
    let input = input.ok_or((2, "missing input; use --help".into()))?;
    // Rust's WASI libc does not initialize its cwd from initial-cwd. Resolve
    // paths against the standard host value without assuming a mount spelling.
    let cwd = cwd_binding::wasi::cli::environment::initial_cwd();
    let resolve = |name: &str| {
        let path = Path::new(name);
        if path.is_absolute() {
            path.to_path_buf()
        } else {
            Path::new(cwd.as_deref().unwrap_or("/")).join(path)
        }
    };
    let mut bytes = Vec::new();
    if input == "-" {
        std::io::stdin()
            .take(32 * 1024 * 1024 + 1)
            .read_to_end(&mut bytes)
            .map_err(io_error)?;
    } else {
        std::fs::File::open(resolve(&input))
            .map_err(io_error)?
            .take(32 * 1024 * 1024 + 1)
            .read_to_end(&mut bytes)
            .map_err(io_error)?;
    }
    if bytes.len() > 32 * 1024 * 1024 {
        return Err((1, "input exceeds 32 MiB".into()));
    }
    let format = format.or_else(|| Format::from_bytes(&bytes)).or_else(|| {
        if input == "-" {
            None
        } else {
            Format::from_path(Path::new(&input))
        }
    });
    let markdown = match anydoc::to_markdown_bytes(&bytes, format) {
        Ok(text) => text,
        Err(ConvertError::NeedsOcr { .. }) if hosted => {
            hosted_ocr(&bytes, &api_url).map_err(|e| (4, e))?
        }
        Err(error @ ConvertError::NeedsOcr { .. }) => {
            return Err((
                3,
                format!(
                    "{error}; enable --ocr hosted and grant an OCR connection to use hosted OCR"
                ),
            ));
        }
        Err(error) => return Err((1, format!("{}: {error}", error.code()))),
    };
    match output.as_deref() {
        Some(file) if file != "-" => std::fs::write(resolve(file), markdown).map_err(io_error)?,
        _ => std::io::stdout()
            .write_all(markdown.as_bytes())
            .map_err(io_error)?,
    }
    Ok(())
}

fn io_error(error: std::io::Error) -> (u8, String) {
    (1, error.to_string())
}

fn hosted_ocr(pdf: &[u8], api_url: &str) -> Result<String, String> {
    // A boundary absent from the binary document makes framing unambiguous.
    let mut boundary = "emmux-anydoc-ocr-boundary".to_string();
    while pdf
        .windows(boundary.len())
        .any(|w| w == boundary.as_bytes())
    {
        boundary.push('x');
    }
    let mut body = format!("--{boundary}\r\nContent-Disposition: form-data; name=\"options\"\r\n\r\n{{\"parsers\":[{{\"type\":\"pdf\",\"mode\":\"auto\"}}],\"origin\":\"anydoc@0.2.4\"}}\r\n--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"document.pdf\"\r\nContent-Type: application/pdf\r\n\r\n").into_bytes();
    body.extend_from_slice(pdf);
    body.extend_from_slice(format!("\r\n--{boundary}--\r\n").as_bytes());
    let response = waki::Client::new()
        .post(&format!("{}/v2/parse", api_url.trim_end_matches('/')))
        .header(
            "content-type",
            format!("multipart/form-data; boundary={boundary}"),
        )
        .body(body)
        .send()
        .map_err(|_| "hosted OCR network access denied or request failed".to_string())?;
    let status = response.status_code();
    if !(200..300).contains(&status) {
        return Err(format!("hosted OCR HTTP {status}"));
    }
    let raw = response
        .body()
        .map_err(|_| "hosted OCR response failed".to_string())?;
    let reply: serde_json::Value =
        serde_json::from_slice(&raw).map_err(|_| "invalid hosted OCR response".to_string())?;
    if reply["success"] != true {
        return Err("hosted OCR service did not succeed".into());
    }
    let markdown = reply["data"]["markdown"]
        .as_str()
        .filter(|s| !s.is_empty())
        .ok_or("hosted OCR returned no Markdown")?;
    Ok(if markdown.ends_with('\n') {
        markdown.to_string()
    } else {
        format!("{markdown}\n")
    })
}
