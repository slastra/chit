// chit's right-click menu. Each entry hands what was clicked to chit on
// this computer (the native messaging host `chit firefox install` sets up),
// which saves it as a note: through chitd when it runs, so it works
// offline, or straight to the server.

const HOST = "us.lastra.chit";
const MAX_BYTES = 250 * 1024 * 1024; // the server's limit for a file

const ENTRIES = [
  { id: "selection", contexts: ["selection"], title: "Save selection to chit" },
  { id: "image", contexts: ["image"], title: "Save image to chit" },
  { id: "video", contexts: ["video"], title: "Save video to chit" },
  { id: "page", contexts: ["page"], title: "Save page to chit" },
];

function createMenus() {
  return browser.menus.removeAll().then(() => {
    for (const e of ENTRIES) browser.menus.create(e);
  });
}

// mediaName is a file name for a picture or video: its address's last
// part, or what it is.
function mediaName(url, kind) {
  try {
    const u = new URL(url);
    const last = decodeURIComponent(u.pathname.split("/").pop() || "");
    if (u.protocol.startsWith("http") && last) return last;
  } catch (_) {
    // not a URL we can read a name from
  }
  return kind;
}

function readAsBase64(blob) {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(blob);
  });
}

// fetchMedia gets a picture's or video's bytes with the page's cookies.
// A blob: address is a video streamed in pieces, which can't be fetched.
async function fetchMedia(url, kind) {
  if (!url || url.startsWith("blob:")) {
    throw new Error("it streams, so it can't be downloaded");
  }
  const res = await fetch(url, { credentials: "include" });
  if (!res.ok) throw new Error(`the site answered ${res.status}`);
  const declared = Number(res.headers.get("content-length") || 0);
  if (declared > MAX_BYTES) throw new Error("it is over chit's 250 MB limit");
  const blob = await res.blob();
  if (blob.size > MAX_BYTES) throw new Error("it is over chit's 250 MB limit");
  if (blob.size === 0) throw new Error("it came through empty");
  return { name: mediaName(url, kind), type: blob.type, data: await readAsBase64(blob) };
}

function notify(title, message) {
  return browser.notifications.create({
    type: "basic",
    iconUrl: browser.runtime.getURL("icons/chit-96.png"),
    title,
    message,
  });
}

// save sends one clip to chit and says how it went.
async function save(info, tab) {
  const kind = info.menuItemId;
  const clip = {
    kind,
    pageUrl: info.pageUrl || (tab && tab.url) || "",
    pageTitle: (tab && tab.title) || "",
    selection: info.selectionText || "",
    srcUrl: info.srcUrl || "",
  };
  let skipped = "";
  if (kind === "image" || kind === "video") {
    try {
      clip.media = await fetchMedia(info.srcUrl, kind);
    } catch (e) {
      skipped = `The ${kind} itself isn't in it: ${e.message}. Its address is.`;
    }
  }
  let reply;
  try {
    reply = await browser.runtime.sendNativeMessage(HOST, { id: 1, method: "save", params: clip });
  } catch (e) {
    const missing = /No such native application|not found/i.test(String(e && e.message));
    return notify(
      "Couldn't reach chit",
      missing ? "Run `chit firefox install` on this computer, then restart Firefox." : String(e && e.message),
    );
  }
  if (!reply || reply.error) {
    return notify("Couldn't save to chit", (reply && reply.error) || "chit didn't answer");
  }
  const title = (reply.result && reply.result.title) || "Saved";
  return notify("Saved to chit", skipped ? `${title}\n${skipped}` : title);
}

browser.menus.onClicked.addListener((info, tab) => {
  if (ENTRIES.some((e) => e.id === info.menuItemId)) save(info, tab);
});
createMenus();

// for tests in Node, which load this file with a fake `browser`
if (typeof module !== "undefined") module.exports = { ENTRIES, mediaName, fetchMedia, save };
