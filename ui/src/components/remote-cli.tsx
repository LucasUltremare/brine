import { useCallback, useEffect, useState } from "react";
import { remoteBase, remoteLine, type RemoteCLI } from "../lib/agent";
import { copyText } from "../lib/clipboard";
import { api, type Address, type MCPConnection } from "../lib/api";
import { useFeed, useFeedEvent } from "../lib/feed";
import { locale } from "../lib/i18n";
import { navigate } from "../lib/router";
import { ago } from "../lib/sessions";
import { Icon } from "./icons";

const REMOTE: { id: RemoteCLI; name: string }[] = [
  { id: "claude", name: "Claude Code" },
  { id: "codex", name: "Codex" },
  { id: "gemini", name: "Gemini CLI" },
];

/** A command to run in a terminal, with a button to copy it. */
export function Command({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="mt-2 flex items-start gap-2">
      <pre className="code min-w-0 flex-1 break-all whitespace-pre-wrap">{text}</pre>
      <button
        type="button"
        className="btn sm"
        onClick={() =>
          void copyText(text).then((ok) => {
            setCopied(ok);
            setTimeout(() => setCopied(false), 1500);
          })
        }
      >
        <Icon name={copied ? "check" : "copy"} size={13} /> {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

/** What to do in each CLI after the line. */
function after(cli: RemoteCLI): string {
  switch (cli) {
    case "claude":
      return "It opens the browser to sign in. With an older Claude Code, start it, run /mcp and sign in to brine.";
    case "codex":
      return "Codex signs in right away.";
    case "gemini":
      return "Then start Gemini CLI and run /mcp auth brine.";
  }
}

/** The computers let in, kept fresh by the feed. */
function useConnections(onError: (m: string) => void) {
  const [list, setList] = useState<MCPConnection[] | null>(null);
  const load = useCallback(() => {
    api
      .mcpConnections()
      .then((r) => setList(r.connections))
      .catch((e: Error) => onError(e.message));
  }, [onError]);
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) load();
  }, [connected, load]);
  useFeedEvent("mcp.connections", load);
  return { list, load };
}

/**
 * Settings → Agent: connect Claude Code, Codex or Gemini CLI on another
 * computer. One line, no secret: the CLI signs in through its browser and a
 * device with full access picks the number it shows.
 */
export function RemoteCLIs({ onError }: { onError: (m: string) => void }) {
  const [cli, setCLI] = useState<RemoteCLI>("claude");
  const [addresses, setAddresses] = useState<Address[] | null>(null);
  const { list, load } = useConnections(onError);
  // A computer that connects while this is open is announced.
  const [opened] = useState(() => Date.now());
  useEffect(() => {
    api
      .network()
      .then((n) => setAddresses(n.addresses))
      .catch(() => setAddresses([]));
  }, []);
  const fresh = list?.find((c) => Date.parse(c.created_at) >= opened - 5000);

  const base = addresses ? remoteBase(location.origin, addresses) : undefined;
  const remove = (c: MCPConnection) => {
    api
      .removeMCPConnection(c.id)
      .then(load)
      .catch((e: Error) => onError(e.message));
  };

  return (
    <>
      <p className="h3 mt-4 text-[13px]">On another computer</p>
      {addresses === null ? null : base ? (
        <>
          <div className="seg mt-2" role="group" aria-label="CLI">
            {REMOTE.map((c) => (
              <button key={c.id} type="button" aria-pressed={cli === c.id} onClick={() => setCLI(c.id)}>
                {c.name}
              </button>
            ))}
          </div>
          <Command text={remoteLine(cli, base.url, base.private)} />
          <p className="sub mt-1.5 text-[12px]">
            {after(cli)} Its browser opens a Brine page with a number: choose the same number here, or on any device
            with full access. There is no token to copy.
          </p>
          {cli === "gemini" && base.private ? (
            <p className="sub mt-1.5 text-[12px]">
              The part after && turns on oauth.allowPrivateNetwork for brine in Gemini CLI's settings: it refuses to
              sign in to Tailscale's private addresses without it.
            </p>
          ) : null}
        </>
      ) : (
        <div className="note mt-2">
          <Icon name="info" size={15} />
          <span>
            Other computers connect over HTTPS. Turn on Tailscale (with HTTPS) or a Cloudflare Tunnel first.{" "}
            <button type="button" className="link" onClick={() => navigate("/settings/network")}>
              Open Network settings
            </button>
          </span>
        </div>
      )}
      {fresh ? (
        <p className="note mt-3" role="status">
          <Icon name="check" size={15} className="c-green" />
          <span>{`${fresh.name} is connected.`}</span>
        </p>
      ) : null}
      {list && list.length > 0 ? (
        <>
          <p className="h3 mt-4 text-[13px]">Connected computers</p>
          <ul className="divide mt-2 rounded-[12px] border border-[var(--line)]">
            {list.map((c) => (
              <li key={c.id} className="srow">
                <span className="ic">
                  <Icon name="monitor" size={16} />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="h3 trunc text-[13.5px]">{c.name}</p>
                  <p className="sub" title={new Date(c.last_used_at).toLocaleString(locale)}>
                    {`Last used ${ago(c.last_used_at)} · approved by ${c.approved_by}`}
                  </p>
                </div>
                <button type="button" className="btn sm" onClick={() => remove(c)} aria-label={`Remove ${c.name}`}>
                  Remove
                </button>
              </li>
            ))}
          </ul>
        </>
      ) : null}
      <p className="sub mt-3 text-[12px]">
        SSH works too: <span className="code">brine mcp</span> on the computer running Brine shows how.
      </p>
    </>
  );
}
