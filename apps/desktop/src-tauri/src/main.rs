#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod owner;

use owner::{BridgeError, MAX_REQUEST_BYTES, MAX_RESPONSE_BYTES};
use serde_json::{json, Value};
use std::{
    io::{BufRead, BufReader, Read, Write},
    path::PathBuf,
    process::{Child, ChildStdin, Command, Stdio},
    sync::{
        atomic::{AtomicU64, Ordering},
        mpsc, Arc, Mutex,
    },
    time::Duration,
};
use tauri::{Manager, State, WebviewWindow};
use tauri_plugin_dialog::DialogExt;

struct Bridge {
    child: Child,
    input: ChildStdin,
    replies: mpsc::Receiver<Result<Vec<u8>, BridgeError>>,
    sequence: u64,
    failed: bool,
    generation: u64,
}
static NEXT_GENERATION: AtomicU64 = AtomicU64::new(1);

impl Bridge {
    fn spawn() -> Result<Self, BridgeError> {
        let binary = bridge_binary()?;
        let listen =
            std::env::var("SECURE_LISTEN_ADDRESS").unwrap_or_else(|_| "127.0.0.1:0".into());
        let owner = std::env::var("SECURE_OWNER_LABEL").unwrap_or_else(|_| "Local owner".into());
        let mut command = Command::new(binary);
        command
            .args(["--listen", &listen, "--owner", &owner])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x08000000); // CREATE_NO_WINDOW
        }
        let mut child = command.spawn().map_err(|_| {
            BridgeError::new(
                "RUNTIME_UNAVAILABLE",
                "The bundled bridge could not start. Reinstall Secure or rebuild the sidecar.",
            )
        })?;
        let input = child.stdin.take().ok_or_else(BridgeError::protocol)?;
        let output = child.stdout.take().ok_or_else(BridgeError::protocol)?;
        let (sender, replies) = mpsc::sync_channel(1);
        std::thread::spawn(move || {
            let mut reader = BufReader::new(output);
            loop {
                let mut line = Vec::with_capacity(4096);
                let mut bounded = Read::by_ref(&mut reader).take((MAX_RESPONSE_BYTES + 1) as u64);
                match bounded.read_until(b'\n', &mut line) {
                    Ok(0) => {
                        let _ = sender.send(Err(BridgeError::new(
                            "SESSION_ENDED",
                            "The private bridge stopped. Restart Secure.",
                        )));
                        break;
                    }
                    Ok(_) if line.len() <= MAX_RESPONSE_BYTES && line.last() == Some(&b'\n') => {
                        if sender.send(Ok(line)).is_err() {
                            break;
                        }
                    }
                    _ => {
                        let _ = sender.send(Err(BridgeError::protocol()));
                        break;
                    }
                }
            }
        });
        Ok(Self {
            child,
            input,
            replies,
            sequence: 0,
            failed: false,
            generation: NEXT_GENERATION.fetch_add(1, Ordering::Relaxed),
        })
    }

    fn call(&mut self, method: &str, params: Value) -> Result<Value, BridgeError> {
        owner::validate_request(method, &params)?;
        self.call_private(method, params)
    }

    // Only native-selected paths reach this internal request path. Renderer
    // commands are validated before mapping dialogs to private bridge methods.
    fn call_private(&mut self, method: &str, params: Value) -> Result<Value, BridgeError> {
        if self.failed {
            return Err(BridgeError::new(
                "SESSION_ENDED",
                "The bridge session ended. Restart Secure.",
            ));
        }
        self.sequence = self
            .sequence
            .checked_add(1)
            .ok_or_else(BridgeError::protocol)?;
        let request_id = format!("owner-{}", self.sequence);
        let mut request =
            serde_json::to_vec(&json!({ "id": request_id, "method": method, "params": params }))
                .map_err(|_| BridgeError::protocol())?;
        if request.len() >= MAX_REQUEST_BYTES {
            return Err(BridgeError::new(
                "SIZE_LIMIT",
                "The owner request is too large.",
            ));
        }
        request.push(b'\n');
        if self
            .input
            .write_all(&request)
            .and_then(|_| self.input.flush())
            .is_err()
        {
            self.stop();
            return Err(BridgeError::new(
                "SESSION_ENDED",
                "The bridge disconnected. Delivery state may be unknown. Restart Secure.",
            ));
        }
        let response = match self.replies.recv_timeout(Duration::from_secs(15)) {
            Ok(Ok(line)) => owner::decode_response(&line, &request_id),
            Ok(Err(error)) => Err(error),
            Err(_) => Err(BridgeError::new("BRIDGE_TIMEOUT", "The bridge stopped responding. This session was closed; delivery may be unknown. Restart Secure.")),
        };
        if response.as_ref().is_err_and(|error| {
            matches!(
                error.code.as_str(),
                "BRIDGE_PROTOCOL" | "BRIDGE_TIMEOUT" | "SESSION_ENDED"
            )
        }) {
            self.stop();
        }
        response
    }

    fn stop(&mut self) {
        self.failed = true;
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
    fn shutdown(&mut self) {
        if !self.failed {
            let _ = self.call_private("end_session", json!({}));
        }
        self.stop();
    }
}

impl Drop for Bridge {
    fn drop(&mut self) {
        self.stop();
    }
}

struct BridgeState {
    process: Arc<Mutex<Option<Bridge>>>,
    startup_error: Option<BridgeError>,
}

fn restart_bridge(process: &mut Option<Bridge>) -> Result<Value, BridgeError> {
    if let Some(mut old) = process.take() {
        old.shutdown();
    }
    let mut fresh = Bridge::spawn()?;
    let snapshot = fresh.call("snapshot", json!({}))?;
    *process = Some(fresh);
    Ok(snapshot)
}

fn selected_path(path: PathBuf) -> Result<String, BridgeError> {
    path.into_os_string().into_string().map_err(|_| {
        BridgeError::new(
            "INVALID_SELECTION",
            "Choose a file or folder with a valid Unicode name.",
        )
    })
}

fn bridge_binary() -> Result<PathBuf, BridgeError> {
    let executable = std::env::current_exe().map_err(|_| BridgeError::protocol())?;
    let name = if cfg!(windows) {
        "secure-bridge.exe"
    } else {
        "secure-bridge"
    };
    let packaged = executable
        .parent()
        .ok_or_else(BridgeError::protocol)?
        .join(name);
    if packaged.is_file() {
        return Ok(packaged);
    }
    #[cfg(debug_assertions)]
    {
        let target = env!("TAURI_ENV_TARGET_TRIPLE");
        let suffix = if cfg!(windows) { ".exe" } else { "" };
        let development = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(format!("secure-bridge-{target}{suffix}"));
        if development.is_file() {
            return Ok(development);
        }
    }
    Err(BridgeError::new("RUNTIME_UNAVAILABLE", "The scoped bundled secure-bridge binary is missing. Build the sidecar before launching Secure."))
}

#[tauri::command]
async fn bridge_call(
    window: WebviewWindow,
    state: State<'_, BridgeState>,
    method: String,
    params: Value,
) -> Result<Value, BridgeError> {
    let url = window.url().map_err(|_| BridgeError::protocol())?;
    if !owner::owner_origin_allowed(
        window.label(),
        url.scheme(),
        url.host_str(),
        url.port(),
        cfg!(debug_assertions),
    ) {
        return Err(BridgeError::new(
            "OWNER_REQUIRED",
            "Owner access is restricted to the bundled main application window.",
        ));
    }
    owner::validate_request(&method, &params)?;
    let expected_generation = if matches!(
        method.as_str(),
        "select_attachments" | "accept_transfer" | "save_received_file"
    ) {
        Some(
            state
                .process
                .lock()
                .map_err(|_| BridgeError::protocol())?
                .as_ref()
                .ok_or_else(|| BridgeError::new("SESSION_ENDED", "Start a new session first."))?
                .generation,
        )
    } else {
        None
    };
    let startup_error = state.startup_error.clone();
    let process = state.process.clone();
    let app = window.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let (method, params) = match method.as_str() {
            "select_attachments" => {
                let Some(selected) = app.dialog().file().set_title("Choose files to share after review").blocking_pick_files() else { return Ok(json!({"cancelled":true})); };
                if selected.len() > 20 { return Err(BridgeError::new("SIZE_LIMIT", "Choose no more than 20 files.")); }
                let paths: Result<Vec<_>,BridgeError> = selected.into_iter().map(|file| { let path=file.into_path().map_err(|_| BridgeError::new("INVALID_SELECTION", "Choose ordinary local files."))?; selected_path(path) }).collect();
                ("stage_attachments".to_owned(), json!({"paths": paths?}))
            }
            "accept_transfer" => {
                let Some(folder) = app.dialog().file().set_title("Choose download folder and accept these files").blocking_pick_folder() else { return Ok(json!({"cancelled":true})); };
                let directory=folder.into_path().map_err(|_| BridgeError::new("INVALID_SELECTION", "Choose a local download folder."))?;
                (method, json!({"transferId":params["transferId"], "directory":selected_path(directory)?}))
            }
            "save_received_file" => {
                let basename=params.get("basename").and_then(Value::as_str).unwrap_or("Secure attachment").replace(['/', '\\', ':'], "_");
                let Some(file) = app.dialog().file().set_title("Save a verified attachment copy").set_file_name(&basename).blocking_save_file() else { return Ok(json!({"cancelled":true})); };
                let destination=file.into_path().map_err(|_| BridgeError::new("INVALID_SELECTION", "Choose a local destination."))?;
                ("copy_received_file".to_owned(), json!({"transferId":params["transferId"],"attachmentId":params["attachmentId"],"path":selected_path(destination)?}))
            }
            _ => (method,params),
        };
        let mut guard = process.lock().map_err(|_| {
            BridgeError::new(
                "SESSION_ENDED",
                "Bridge state is unavailable. Restart Secure.",
            )
        })?;
        if expected_generation.is_some_and(|expected| guard.as_ref().map(|bridge| bridge.generation) != Some(expected)) {
            return Err(BridgeError::new("SESSION_CHANGED", "The session changed while the file dialog was open. Choose the files or folder again."));
        }
        if method == "restart_session" {
            return restart_bridge(&mut guard);
        }
        guard
            .as_mut()
            .ok_or_else(|| {
                startup_error.unwrap_or_else(|| {
                    BridgeError::new("SESSION_ENDED", "Choose Start new session to reconnect.")
                })
            })?
            .call_private(&method, params)
    })
    .await
    .map_err(|_| BridgeError::protocol())?
}

fn main() {
    let started = Bridge::spawn();
    let (process, startup_error) = match started {
        Ok(bridge) => (Some(bridge), None),
        Err(error) => (None, Some(error)),
    };
    let application = tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .manage(BridgeState {
            process: Arc::new(Mutex::new(process)),
            startup_error,
        })
        .invoke_handler(tauri::generate_handler![bridge_call])
        .build(tauri::generate_context!())
        .expect("Unable to build the native Secure window");
    application.run(|handle, event| {
        if matches!(
            event,
            tauri::RunEvent::Exit | tauri::RunEvent::ExitRequested { .. }
        ) {
            if let Ok(mut process) = handle.state::<BridgeState>().process.lock() {
                if let Some(mut bridge) = process.take() {
                    bridge.shutdown();
                }
            }
        }
    });
}

#[cfg(test)]
mod lifecycle_tests {
    use super::*;

    #[test]
    fn fresh_session_replaces_bridge_without_restarting_window() {
        let mut process = Some(Bridge::spawn().unwrap());
        let old = process
            .as_mut()
            .unwrap()
            .call("snapshot", json!({}))
            .unwrap();
        let source = std::env::temp_dir().join(format!(
            "secure-native-restart-{}-{}.txt",
            std::process::id(),
            process.as_ref().unwrap().generation
        ));
        std::fs::write(&source, b"synthetic native cleanup test").unwrap();
        let selected = process
            .as_mut()
            .unwrap()
            .call_private(
                "stage_attachments",
                json!({"paths":[source.to_string_lossy()]}),
            )
            .unwrap();
        let mut attachment = None;
        for _ in 0..200 {
            let state = process
                .as_mut()
                .unwrap()
                .call("snapshot", json!({}))
                .unwrap();
            attachment = state["selections"]
                .as_array()
                .unwrap()
                .iter()
                .find(|value| {
                    value["selectionId"] == selected["selectionId"] && value["state"] == "ready"
                })
                .and_then(|value| {
                    value["items"][0]["attachmentId"]
                        .as_str()
                        .map(str::to_owned)
                });
            if attachment.is_some() {
                break;
            }
            std::thread::sleep(Duration::from_millis(5));
        }
        let attachment = attachment.expect("native-selected staging should become ready");
        let stage_path = std::fs::read_dir(std::env::temp_dir())
            .unwrap()
            .filter_map(Result::ok)
            .filter(|entry| {
                entry
                    .file_name()
                    .to_string_lossy()
                    .starts_with("secure-staging-")
            })
            .map(|entry| entry.path().join(&attachment))
            .find(|path| path.is_file())
            .expect("owned staged snapshot must exist");
        let fresh = restart_bridge(&mut process).unwrap();
        assert!(
            !stage_path.exists(),
            "normal reset must gracefully remove private staging"
        );
        std::fs::remove_file(source).unwrap();
        assert_ne!(old["sessionId"], fresh["sessionId"]);
        assert_ne!(
            old["runtime"]["fingerprint"],
            fresh["runtime"]["fingerprint"]
        );
        assert_ne!(old["runtime"]["hostToken"], fresh["runtime"]["hostToken"]);
        assert_eq!(fresh["ended"], false);
        assert!(fresh["agents"].as_array().unwrap().is_empty());
    }

    #[test]
    fn bundled_sidecar_answers_private_stdio_and_stops_with_owner() {
        let mut bridge =
            Bridge::spawn().expect("build the bundled sidecar before the native smoke test");
        let initial = bridge.call("snapshot", json!({})).unwrap();
        assert_eq!(
            initial["runtime"]["fingerprint"].as_str().unwrap().len(),
            64
        );
        assert!(initial["messages"].as_array().unwrap().is_empty());
        let agent = bridge
            .call(
                "register_agent",
                json!({ "hostKind": "Native smoke", "ownerLabel": "Test owner" }),
            )
            .unwrap();
        assert_eq!(agent["hostKind"], "Native smoke");
        assert_eq!(
            bridge.call("exec", json!({})).unwrap_err().code,
            "METHOD_NOT_ALLOWED"
        );
        bridge.stop();
        assert!(bridge.child.try_wait().unwrap().is_some());
        assert_eq!(
            bridge.call("snapshot", json!({})).unwrap_err().code,
            "SESSION_ENDED"
        );
    }
}
