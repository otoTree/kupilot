import React from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { authMode, initializeAuth, login } from "./auth";
import { setAPIIdentity } from "./api";
import "./styles.css";

const root = createRoot(document.getElementById("root")!);

initializeAuth()
  .then((token) => {
    if (!token && authMode !== "dev") {
      root.render(
        <main className="loginScreen">
          <section>
            <span className="brandMark">K</span>
            <h1>KubePilot</h1>
            <p>使用企业身份登录应用交付平台</p>
            <button className="primary" onClick={() => void login()}>
              登录
            </button>
          </section>
        </main>,
      );
      return;
    }
    setAPIIdentity(token);
    root.render(
      <React.StrictMode>
        <App />
      </React.StrictMode>,
    );
  })
  .catch((error) =>
    root.render(
      <main className="loginScreen">
        <section>
          <h1>登录失败</h1>
          <p>{String(error)}</p>
          <button className="primary" onClick={() => void login()}>
            重新登录
          </button>
        </section>
      </main>,
    ),
  );
