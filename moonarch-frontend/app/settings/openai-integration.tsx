"use client";

import { useEffect, useState } from "react";
import { Skeleton } from "../ui/skeleton";
import { Badge, Button, Card, CardHeader, Field, Input, Note, Select } from "../ui/components";

type Settings = {
  configured: boolean;
  model: string;
  models: string[];
  enabled: boolean;
  revision: number;
  testedAt: string | null;
};

const errors: Record<string, string> = {
  KEY_REJECTED: "OpenAI rejected the saved key. Replace it and test again.",
  MODEL_UNAVAILABLE: "This key cannot access the selected model. Check its permissions or choose another model.",
  OPENAI_LIMIT: "OpenAI reported a rate or quota limit. Check the project's limits and billing.",
  BUDGET_REACHED: "The workspace AI budget or daily request limit has been reached.",
  INVALID_REPLY: "The model returned an unexpected response. Test again.",
  REQUEST_REJECTED: "OpenAI rejected the test request for this model.",
  OPENAI_UNAVAILABLE: "OpenAI could not be reached. Try again.",
  SETTINGS_CHANGED: "Another session updated these settings. Reload before saving.",
  INVALID_AI_SETTINGS: "Check the API key and selected model, then save again.",
  LOGIN_REQUIRED: "Your operator session expired. Sign in again.",
  LOCAL_OPERATOR_REQUIRED: "The operator control connection is unavailable.",
};

async function requestSettings(body?: object, signal?: AbortSignal): Promise<Settings> {
  const response = await fetch("/api/ai-integration", {
    method: body ? "POST" : "GET",
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
    cache: "no-store",
    signal,
  });
  const data = await response.json();
  if (!response.ok) throw Error(errors[data.code] ?? "OpenAI settings are unavailable. Try again.");
  return data;
}

function modelLabel(id: string) {
  const [, version, variant] = id.split("-");
  return variant ? `GPT-${version} ${variant[0].toUpperCase()}${variant.slice(1)}` : `GPT-${version}`;
}

export function OpenAIIntegration() {
  const [settings, setSettings] = useState<Settings | null>(null);
  const [key, setKey] = useState("");
  const [model, setModel] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [busy, setBusy] = useState<"save" | "test" | null>(null);
  const [refresh, setRefresh] = useState(0);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");

  function display(value: Settings) {
    setSettings(value);
    setModel(value.model);
    setEnabled(value.enabled);
    setKey("");
  }
  useEffect(() => {
    const controller = new AbortController();
    requestSettings(undefined, controller.signal).then((value) => {
      if (!controller.signal.aborted) display(value);
    }).catch((cause) => {
      if (!controller.signal.aborted) setError(cause.message);
    });
    return () => controller.abort();
  }, [refresh]);

  const groups = new Map<string, string[]>();
  for (const id of settings?.models ?? []) {
    const family = "GPT-" + id.split("-")[1][0];
    const options = groups.get(family);
    if (options) options.push(id);
    else groups.set(family, [id]);
  }
  const dirty = !!key.trim() || model !== settings?.model || enabled !== settings?.enabled;
  async function submit(action: "save" | "test") {
    if (!settings || busy) return;
    setBusy(action);
    setMessage("");
    setError("");
    try {
      const value = await requestSettings(action === "save"
        ? { action, revision: settings.revision, model, enabled, apiKey: key.trim() || undefined }
        : { action, revision: settings.revision });
      display(value);
      setMessage(action === "test" ? `Connection verified. ${value.model} responded.` : "OpenAI settings saved.");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "The request failed. Try again.");
    } finally {
      setBusy(null);
    }
  }
  return (
    <Card id="openai-integration">
      <CardHeader title="OpenAI integration">
        {settings && <Badge tone={settings.configured ? "good" : ""}>{settings.configured ? "Key saved" : "No key saved"}</Badge>}
      </CardHeader>
      {settings ? (
        <form className="ai-settings" onSubmit={(event) => { event.preventDefault(); void submit("save"); }}>
          <div className="tradecontrols">
            <Field>
              OpenAI API key
              <Input type="password" autoComplete="new-password" spellCheck={false} maxLength={1024}
                value={key} disabled={!!busy} required={!settings.configured}
                placeholder={settings.configured ? "••••••••  ·  Enter to replace" : "Enter your API key"}
                onChange={(event) => { setKey(event.target.value); setMessage(""); setError(""); }} />
            </Field>
            <Field>
              Decision model
              <Select value={model} disabled={!!busy} onChange={(event) => { setModel(event.target.value); setMessage(""); setError(""); }}>
                {Array.from(groups, ([family, ids]) => (
                  <optgroup key={family} label={family}>
                    {ids.map((id) => <option key={id} value={id}>{modelLabel(id)}</option>)}
                  </optgroup>
                ))}
              </Select>
            </Field>
          </div>
          <Field className="ai-opt-in">
            <Input type="checkbox" checked={enabled} disabled={!!busy} onChange={(event) => { setEnabled(event.target.checked); setMessage(""); }} />
            Use this model for auto-trade entry decisions
          </Field>
          <Note>Applies to Paper and Live Market simulations. Qualified entries wait for the model review. Each review and connection test uses the workspace AI budget.</Note>
          <div className="ai-buttons">
            <Button type="submit" variant="primary" disabled={!!busy || !dirty || (!settings.configured && !key.trim())}>
              {busy === "save" ? "Saving…" : "Save settings"}
            </Button>
            <Button disabled={!!busy || !settings.configured || dirty} onClick={() => void submit("test")}>
              {busy === "test" ? "Testing…" : "Test API key"}
            </Button>
            {settings.testedAt && <span className="note">Last verified {new Date(settings.testedAt).toLocaleString()}</span>}
          </div>
        </form>
      ) : !error && <Skeleton label="Loading OpenAI settings" />}
      {message && <p className="notice" role="status">{message}</p>}
      {error && <div className="error" role="alert">{error} <Button disabled={!!busy} onClick={() => {
        setSettings(null); setKey(""); setError(""); setMessage(""); setRefresh((value) => value + 1);
      }}>Reload settings</Button></div>}
    </Card>
  );
}
