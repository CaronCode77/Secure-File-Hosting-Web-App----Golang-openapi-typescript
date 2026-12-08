import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "./api/client";
import type { components } from "./api/schema";

type User = components["schemas"]["UserResponse"];
type Folder = components["schemas"]["FolderResponse"];
type StoredFile = components["schemas"]["FileResponse"];

function messageFrom(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (typeof error === "object" && error !== null && "detail" in error) {
    const detail = error.detail;
    if (typeof detail === "string") return detail;
  }
  return "The request could not be completed.";
}

export default function App() {
  const [user, setUser] = useState<User | null>(null);
  const [authMode, setAuthMode] = useState<"login" | "register">("login");
  const [page, setPage] = useState<"public" | "mine">("public");
  const [folders, setFolders] = useState<Folder[]>([]);
  const [files, setFiles] = useState<StoredFile[]>([]);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  const loadWorkspace = useCallback(async () => {
    const [folderResult, fileResult] = await Promise.all([
      api.GET("/api/folders"),
      page === "public" ? api.GET("/api/files/public") : api.GET("/api/files/mine")
    ]);
    if (folderResult.error) throw new Error(messageFrom(folderResult.error));
    if (fileResult.error) throw new Error(messageFrom(fileResult.error));
    setFolders(folderResult.data);
    setFiles(fileResult.data);
  }, [page]);

  useEffect(() => {
    const token = localStorage.getItem("token");
    if (!token) return;
    api.GET("/api/me").then(({ data, error: requestError }) => {
      if (requestError || !data) {
        localStorage.removeItem("token");
        setError(messageFrom(requestError));
        return;
      }
      setUser(data);
    }).catch(() => {
      localStorage.removeItem("token");
      setError("Could not verify your session. Please sign in again.");
    });
  }, []);

  useEffect(() => {
    if (!user) return;
    loadWorkspace().catch((loadError: unknown) => setError(messageFrom(loadError)));
  }, [loadWorkspace, user]);

  async function submitAuth(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError("");
    setBusy(true);
    const form = new FormData(event.currentTarget);
    const username = String(form.get("username") || "");
    const email = String(form.get("email") || "");
    const password = String(form.get("password") || "");
    try {
      if (authMode === "register") {
        const { error: registerError } = await api.POST("/api/auth/register", {
          body: { username, email, password }
        });
        if (registerError) throw new Error(messageFrom(registerError));
      }
      const { data, error: loginError } = await api.POST("/api/auth/login", {
        body: { email, password }
      });
      if (loginError) throw new Error(messageFrom(loginError));
      if (!data) throw new Error("Login response was empty.");
      localStorage.setItem("token", data.access_token);
      setUser(data.user);
    } catch (authError) {
      setError(messageFrom(authError));
    } finally {
      setBusy(false);
    }
  }

  async function createFolder(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const name = String(form.get("folderName") || "");
    const parentValue = String(form.get("parentId") || "");
    try {
      const { error: requestError } = await api.POST("/api/folders", {
        body: { name, parent_id: parentValue || null }
      });
      if (requestError) throw new Error(messageFrom(requestError));
      formElement.reset();
      setError("");
      setNotice("Folder created.");
      await loadWorkspace();
    } catch (requestError) {
      setError(messageFrom(requestError));
    }
  }

  async function uploadFile(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const payload = new FormData();
    const file = form.get("file");
    if (!(file instanceof File) || !file.size) {
      setError("Choose a file to upload.");
      return;
    }
    payload.append("file", file);
    payload.append("is_public", String(form.get("is_public") === "on"));
    const folderId = String(form.get("folder_id") || "");
    if (folderId) payload.append("folder_id", folderId);

    setBusy(true);
    setError("");
    try {
      const response = await fetch("/api/files", {
        method: "POST",
        headers: { Authorization: `Bearer ${localStorage.getItem("token")}` },
        body: payload
      });
      const body: unknown = await response.json();
      if (!response.ok) throw new Error(messageFrom(body));
      setNotice("File uploaded.");
      formElement.reset();
      await loadWorkspace();
    } catch (uploadError) {
      setError(messageFrom(uploadError));
    } finally {
      setBusy(false);
    }
  }

  async function setVisibility(file: StoredFile) {
    try {
      const { error: requestError } = await api.PATCH("/api/files/{file_id}/visibility", {
        params: { path: { file_id: file.id } },
        body: { is_public: !file.is_public }
      });
      if (requestError) throw new Error(messageFrom(requestError));
      await loadWorkspace();
    } catch (requestError) {
      setError(messageFrom(requestError));
    }
  }

  async function deleteFile(file: StoredFile) {
    if (!window.confirm(`Delete "${file.filename}"?`)) return;
    try {
      const { error: requestError } = await api.DELETE("/api/files/{file_id}", {
        params: { path: { file_id: file.id } }
      });
      if (requestError) throw new Error(messageFrom(requestError));
      setNotice("File deleted.");
      await loadWorkspace();
    } catch (requestError) {
      setError(messageFrom(requestError));
    }
  }

  async function deleteFolder(folder: Folder) {
    if (!window.confirm(`Delete empty folder "${folder.name}"?`)) return;
    try {
      const { error: requestError } = await api.DELETE("/api/folders/{folder_id}", {
        params: { path: { folder_id: folder.id } }
      });
      if (requestError) throw new Error(messageFrom(requestError));
      setNotice("Folder deleted.");
      await loadWorkspace();
    } catch (requestError) {
      setError(messageFrom(requestError));
    }
  }

  async function previewFile(file: StoredFile) {
    try {
      const response = await fetch(`/api/files/${file.id}/content`, {
        headers: { Authorization: `Bearer ${localStorage.getItem("token")}` }
      });
      if (!response.ok) throw new Error("Could not load this file.");
      const objectUrl = URL.createObjectURL(await response.blob());
      const link = document.createElement("a");
      link.href = objectUrl;
      link.download = file.filename;
      link.click();
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    } catch (previewError) {
      setError(messageFrom(previewError));
    }
  }

  function logout() {
    localStorage.removeItem("token");
    setUser(null);
    setFiles([]);
    setFolders([]);
  }

  if (!user) {
    return (
      <main className="auth-shell">
        <section className="auth-card">
          <div className="brand-mark">SF</div>
          <p className="eyebrow">PRIVATE BY DESIGN</p>
          <h1>Secure File Hosting</h1>
          <p className="muted">Store and share files with control over who can see them.</p>
          <form onSubmit={submitAuth} className="stack">
            {authMode === "register" && (
              <label>
                Username
                <input name="username" required maxLength={100} autoComplete="username" />
              </label>
            )}
            <label>
              Email
              <input name="email" type="email" required autoComplete="email" />
            </label>
            <label>
              Password
              <input name="password" type="password" required minLength={6} autoComplete={authMode === "login" ? "current-password" : "new-password"} />
            </label>
            {error && <p className="alert error">{error}</p>}
            <button className="primary" disabled={busy}>{authMode === "login" ? "Sign in" : "Create account"}</button>
          </form>
          <button className="text-button" onClick={() => { setError(""); setAuthMode(authMode === "login" ? "register" : "login"); }}>
            {authMode === "login" ? "New here? Create an account" : "Already have an account? Sign in"}
          </button>
        </section>
      </main>
    );
  }

  const folderNames = new Map(folders.map((folder) => [folder.id, folder.name]));

  return (
    <main className="app-shell">
      <header className="topbar">
        <a className="brand" href="#" onClick={(event) => event.preventDefault()}>
          <span className="brand-mark small">SF</span>
          <span>Secure Files</span>
        </a>
        <nav className="tabs" aria-label="File views">
          <button className={page === "public" ? "active" : ""} onClick={() => setPage("public")}>Discover</button>
          <button className={page === "mine" ? "active" : ""} onClick={() => setPage("mine")}>My files</button>
        </nav>
        <div className="account">
          <span>{user.username}</span>
          <button className="text-button" onClick={logout}>Sign out</button>
        </div>
      </header>

      <section className="hero">
        <div>
          <p className="eyebrow">{page === "public" ? "COMMUNITY LIBRARY" : "YOUR WORKSPACE"}</p>
          <h1>{page === "public" ? "Shared files" : "My files & folders"}</h1>
          <p className="muted">{page === "public" ? "Browse files their owners chose to share." : "Your folders and uploads stay under your control."}</p>
        </div>
        <a className="docs-link" href="/docs" target="_blank" rel="noreferrer">API docs ↗</a>
      </section>

      {(error || notice) && (
        <div className={`alert ${error ? "error" : "success"}`} role="status">
          {error || notice}
          <button aria-label="Dismiss" onClick={() => { setError(""); setNotice(""); }}>×</button>
        </div>
      )}

      {page === "mine" && (
        <section className="management-grid">
          <form className="panel stack" onSubmit={createFolder}>
            <div>
              <p className="eyebrow">ORGANIZE</p>
              <h2>Create a folder</h2>
            </div>
            <label>Folder name<input name="folderName" required maxLength={100} placeholder="e.g. Project files" /></label>
            <label>Parent folder
              <select name="parentId" defaultValue="">
                <option value="">Top level</option>
                {folders.map((folder) => <option key={folder.id} value={folder.id}>{folder.name}</option>)}
              </select>
            </label>
            <button className="secondary">Create folder</button>
          </form>
          <form className="panel stack" onSubmit={uploadFile}>
            <div>
              <p className="eyebrow">ADD A FILE</p>
              <h2>Upload securely</h2>
            </div>
            <label>Choose a file<input name="file" type="file" accept=".pdf,.mp4,.jpg,.jpeg,.png" required /></label>
            <label>Save to folder
              <select name="folder_id" defaultValue="">
                <option value="">No folder</option>
                {folders.map((folder) => <option key={folder.id} value={folder.id}>{folder.name}</option>)}
              </select>
            </label>
            <label className="check"><input name="is_public" type="checkbox" /> Make this file public</label>
            <button className="primary" disabled={busy}>Upload file</button>
            <p className="hint">PDF, MP4, JPG or PNG · Maximum 20 MB</p>
          </form>
        </section>
      )}

      {page === "mine" && (
        <section className="panel folder-panel">
          <div className="section-title"><div><p className="eyebrow">FOLDER TREE</p><h2>Your folders</h2></div><span className="count">{folders.length}</span></div>
          {folders.length === 0 ? <p className="muted">No folders yet. Create one above to organize uploads.</p> : (
            <ul className="folder-list">
              {folders.map((folder) => (
                <li key={folder.id}>
                  <span>📁 {folder.parent_id ? `${folderNames.get(folder.parent_id) ?? "Folder"} / ` : ""}{folder.name}</span>
                  <button className="text-button danger" onClick={() => deleteFolder(folder)}>Delete</button>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      <section className="files-section">
        <div className="section-title">
          <div><p className="eyebrow">{page === "public" ? "AVAILABLE TO SIGNED-IN USERS" : "ONLY VISIBLE TO YOU"}</p><h2>{page === "public" ? "Public uploads" : "Your files"}</h2></div>
          <span className="count">{files.length} {files.length === 1 ? "file" : "files"}</span>
        </div>
        {files.length === 0 ? (
          <div className="empty-state"><span>◇</span><h3>No files here yet</h3><p className="muted">{page === "public" ? "Public uploads will appear here." : "Upload a file to get started."}</p></div>
        ) : (
          <div className="file-grid">
            {files.map((file) => (
              <article className="file-card" key={file.id}>
                <div className="file-icon">{file.mime_type === "application/pdf" ? "PDF" : file.mime_type.startsWith("video/") ? "MP4" : "IMG"}</div>
                <div className="file-info">
                  <h3 title={file.filename}>{file.filename}</h3>
                  <p>{formatSize(file.size)} · {file.owner_name || folderNames.get(file.folder_id || "") || "Your file"}</p>
                  {file.folder_id && <span className="tag">{folderNames.get(file.folder_id) || "Folder"}</span>}
                </div>
                <div className="file-actions">
                  <span className={`tag ${file.is_public ? "public" : "private"}`}>{file.is_public ? "Public" : "Private"}</span>
                  <button className="secondary compact" onClick={() => previewFile(file)}>Download</button>
                  {page === "mine" && <button className="text-button" onClick={() => setVisibility(file)}>{file.is_public ? "Make private" : "Make public"}</button>}
                  {page === "mine" && <button className="text-button danger" onClick={() => deleteFile(file)}>Delete</button>}
                </div>
              </article>
            ))}
          </div>
        )}
      </section>
      <footer>Files are stored outside the public web root. Private uploads are only downloadable by their owner.</footer>
    </main>
  );
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
