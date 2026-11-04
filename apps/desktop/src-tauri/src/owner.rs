use serde::Serialize;
use serde_json::Value;

pub const MAX_REQUEST_BYTES: usize = 2 * 1024 * 1024;
pub const MAX_RESPONSE_BYTES: usize = 64 * 1024 * 1024;

#[derive(Debug, Clone, Serialize)]
pub struct BridgeError {
    pub code: String,
    pub message: String,
}

impl BridgeError {
    pub fn new(code: &str, message: &str) -> Self {
        Self {
            code: code.into(),
            message: message.into(),
        }
    }
    pub fn protocol() -> Self {
        Self::new(
            "BRIDGE_PROTOCOL",
            "The private bridge returned an invalid response. Restart Secure.",
        )
    }
}

pub fn validate_method(method: &str) -> Result<(), BridgeError> {
    match method {
        "snapshot"
        | "register_agent"
        | "pair_peer"
        | "trust_peer"
        | "propose_question"
        | "propose_reply"
        | "approve_proposal"
        | "deny_proposal"
        | "cancel_operation"
        | "end_session"
        | "restart_session"
        | "delete_agent"
        | "disconnect_peer"
        | "delete_conversation"
        | "delete_message"
        | "delete_proposal"
        | "select_attachments"
        | "accept_transfer"
        | "save_received_file"
        | "cancel_selection"
        | "remove_attachment"
        | "decline_transfer"
        | "cancel_transfer"
        | "delete_transfer" => Ok(()),
        _ => Err(BridgeError::new(
            "METHOD_NOT_ALLOWED",
            "This operation is not available through the owner interface.",
        )),
    }
}

pub fn owner_origin_allowed(
    label: &str,
    scheme: &str,
    host: Option<&str>,
    port: Option<u16>,
    development: bool,
) -> bool {
    if label != "main" {
        return false;
    }
    let bundled = (scheme == "tauri" && host == Some("localhost") && port.is_none())
        || (matches!(scheme, "http" | "https")
            && host == Some("tauri.localhost")
            && port.is_none());
    bundled || (development && scheme == "http" && host == Some("127.0.0.1") && port == Some(1420))
}

pub fn validate_request(method: &str, params: &Value) -> Result<(), BridgeError> {
    validate_method(method)?;
    if !params.is_object() {
        return Err(BridgeError::new(
            "INVALID_PARAMS",
            "Owner parameters must be a JSON object.",
        ));
    }
    let allowed: Option<&[&str]> = match method {
        "select_attachments" => Some(&[]),
        "accept_transfer" => Some(&["transferId"]),
        "save_received_file" => Some(&["transferId", "attachmentId", "basename"]),
        _ => None,
    };
    if let Some(keys) = allowed {
        if params
            .as_object()
            .unwrap()
            .keys()
            .any(|key| !keys.contains(&key.as_str()))
        {
            return Err(BridgeError::new(
                "NATIVE_SELECTION_REQUIRED",
                "Choose files and destinations in the native owner dialog.",
            ));
        }
        if let Some(basename) = params.get("basename") {
            if !basename
                .as_str()
                .is_some_and(|name| !name.is_empty() && name.len() <= 255)
            {
                return Err(BridgeError::new(
                    "INVALID_PARAMS",
                    "Provide a short attachment filename.",
                ));
            }
        }
        for key in keys.iter().filter(|key| **key != "basename") {
            if !params
                .get(*key)
                .and_then(Value::as_str)
                .is_some_and(|value| !value.is_empty() && value.len() <= 128)
            {
                return Err(BridgeError::new(
                    "INVALID_PARAMS",
                    "Provide a valid transfer and attachment identifier.",
                ));
            }
        }
    }
    if serde_json::to_vec(params)
        .map_err(|_| BridgeError::protocol())?
        .len()
        > MAX_REQUEST_BYTES - 512
    {
        return Err(BridgeError::new(
            "SIZE_LIMIT",
            "The owner request exceeds the private bridge limit.",
        ));
    }
    Ok(())
}

pub fn decode_response(line: &[u8], request_id: &str) -> Result<Value, BridgeError> {
    if line.len() > MAX_RESPONSE_BYTES {
        return Err(BridgeError::protocol());
    }
    let response: Value = serde_json::from_slice(line).map_err(|_| BridgeError::protocol())?;
    if response.get("id").and_then(Value::as_str) != Some(request_id) {
        return Err(BridgeError::protocol());
    }
    match (response.get("result"), response.get("error")) {
        (Some(result), None) => Ok(result.clone()),
        (None, Some(error)) => {
            let code = error
                .get("code")
                .and_then(Value::as_str)
                .ok_or_else(BridgeError::protocol)?;
            let message = error
                .get("message")
                .and_then(Value::as_str)
                .ok_or_else(BridgeError::protocol)?;
            Err(BridgeError::new(code, message))
        }
        _ => Err(BridgeError::protocol()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn file_dialog_commands_never_accept_renderer_paths() {
        assert!(validate_request("select_attachments", &json!({})).is_ok());
        assert_eq!(
            validate_request("select_attachments", &json!({"paths":["C:/private.txt"]}))
                .unwrap_err()
                .code,
            "NATIVE_SELECTION_REQUIRED"
        );
        assert!(validate_request("accept_transfer", &json!({"transferId":"transfer-1"})).is_ok());
        assert_eq!(
            validate_request(
                "accept_transfer",
                &json!({"transferId":"transfer-1","directory":"C:/"})
            )
            .unwrap_err()
            .code,
            "NATIVE_SELECTION_REQUIRED"
        );
        assert!(validate_request(
            "save_received_file",
            &json!({"transferId":"transfer-1","attachmentId":"attachment-1","basename":"file.txt"})
        )
        .is_ok());
        assert_eq!(validate_request("save_received_file", &json!({"transferId":"transfer-1","attachmentId":"attachment-1","path":"C:/overwrite"})).unwrap_err().code,"NATIVE_SELECTION_REQUIRED");
        assert!(validate_request("stage_attachments", &json!({"paths":[]})).is_err());
        assert!(validate_request("copy_received_file", &json!({})).is_err());
    }

    #[test]
    fn arbitrary_shell_filesystem_and_host_methods_are_rejected() {
        for method in [
            "shell",
            "exec",
            "read_file",
            "secure_inbox_poll",
            "",
            "snapshot\n",
        ] {
            assert!(validate_method(method).is_err(), "accepted {method}");
        }
        for method in [
            "snapshot",
            "register_agent",
            "pair_peer",
            "trust_peer",
            "approve_proposal",
            "deny_proposal",
            "propose_question",
            "propose_reply",
            "end_session",
            "cancel_operation",
        ] {
            assert!(validate_method(method).is_ok(), "rejected {method}");
        }
    }

    #[test]
    fn oversized_parameters_and_non_objects_are_rejected() {
        assert!(validate_request("snapshot", &json!([])).is_err());
        assert!(validate_request(
            "propose_question",
            &json!({"body": "x".repeat(2 * 1024 * 1024)})
        )
        .is_err());
        assert!(validate_request("snapshot", &json!({})).is_ok());
    }

    #[test]
    fn replies_are_correlated_and_malformed_or_oversized_frames_fail_closed() {
        assert_eq!(
            decode_response(
                br#"{"id":"owner-7","result":{"sessionId":"test"}}"#,
                "owner-7"
            )
            .unwrap(),
            json!({"sessionId":"test"})
        );
        assert!(decode_response(br#"{"id":"owner-8","result":{}}"#, "owner-7").is_err());
        assert!(decode_response(br#"{"id":"owner-7"}"#, "owner-7").is_err());
        assert!(decode_response(b"not json", "owner-7").is_err());
        assert!(decode_response(&vec![b' '; 64 * 1024 * 1024 + 1], "owner-7").is_err());
    }

    #[test]
    fn valid_owner_snapshots_above_peer_limit_are_accepted() {
        let response = serde_json::to_vec(
            &json!({"id": "owner-8", "result": {"context": "x".repeat(3 * 1024 * 1024)}}),
        )
        .unwrap();
        let snapshot = decode_response(&response, "owner-8").unwrap();
        assert_eq!(snapshot["context"].as_str().unwrap().len(), 3 * 1024 * 1024);
    }

    #[test]
    fn only_main_bundled_origin_or_exact_debug_development_origin_has_owner_access() {
        assert!(owner_origin_allowed(
            "main",
            "tauri",
            Some("localhost"),
            None,
            false
        ));
        assert!(owner_origin_allowed(
            "main",
            "http",
            Some("tauri.localhost"),
            None,
            false
        ));
        assert!(owner_origin_allowed(
            "main",
            "http",
            Some("127.0.0.1"),
            Some(1420),
            true
        ));
        assert!(!owner_origin_allowed(
            "other",
            "tauri",
            Some("localhost"),
            None,
            false
        ));
        assert!(!owner_origin_allowed(
            "main",
            "https",
            Some("example.com"),
            None,
            true
        ));
        assert!(!owner_origin_allowed(
            "main",
            "http",
            Some("127.0.0.1"),
            Some(1421),
            true
        ));
        assert!(!owner_origin_allowed(
            "main",
            "http",
            Some("127.0.0.1"),
            Some(1420),
            false
        ));
    }
}
