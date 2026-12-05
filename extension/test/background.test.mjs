// Runs extension/firefox/background.js with a fake `browser`:
//   node --test extension/test
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../firefox/background.js", import.meta.url), "utf8");

// load runs the script and returns its exports and what it did to the
// browser: the menus it made, the messages it sent, the notices it showed.
function load({ reply, nativeError } = {}) {
  const seen = { menus: [], sent: [], notices: [], clicked: null };
  const browser = {
    menus: {
      removeAll: async () => {},
      create: (e) => seen.menus.push(e),
      onClicked: { addListener: (fn) => (seen.clicked = fn) },
    },
    runtime: {
      getURL: (p) => "moz-extension://test/" + p,
      sendNativeMessage: async (host, msg) => {
        seen.sent.push({ host, msg });
        if (nativeError) throw new Error(nativeError);
        return reply ?? { id: 1, result: { note: "n1", title: "A page" } };
      },
    },
    notifications: { create: async (n) => seen.notices.push(n) },
  };
  // the parts of the web platform the script uses that Node lacks
  class FileReader {
    readAsDataURL(blob) {
      blob.arrayBuffer().then((b) => {
        this.result = `data:${blob.type};base64,` + Buffer.from(b).toString("base64");
        this.onload();
      });
    }
  }
  const module = { exports: {} };
  vm.runInNewContext(source, { browser, module, fetch, URL, FileReader, Number, String, Promise, Error, console });
  return { ...module.exports, seen };
}

test("one entry each for a selection, an image, a video and the page", async () => {
  const { seen } = load();
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(
    JSON.parse(JSON.stringify(seen.menus.map((m) => [m.id, m.contexts.join()]))),
    [["selection", "selection"], ["image", "image"], ["video", "video"], ["page", "page"]],
  );
});

test("a selection is sent with the page", async () => {
  const { save, seen } = load();
  await save({ menuItemId: "selection", selectionText: "oat milk", pageUrl: "https://shop.example/" }, { title: "Shop" });
  assert.equal(seen.sent[0].host, "us.lastra.chit");
  assert.deepEqual(JSON.parse(JSON.stringify(seen.sent[0].msg.params)), {
    kind: "selection", pageUrl: "https://shop.example/", pageTitle: "Shop", selection: "oat milk", srcUrl: "",
  });
  assert.equal(seen.notices[0].title, "Saved to chit");
});

test("an image comes along as its bytes", async () => {
  const { save, seen } = load();
  const png = "iVBORw0KGgo=";
  await save({ menuItemId: "image", srcUrl: "data:image/png;base64," + png, pageUrl: "https://a.example/" }, { title: "A" });
  const media = seen.sent[0].msg.params.media;
  assert.equal(media.type, "image/png");
  assert.equal(media.data, png);
  assert.equal(media.name, "image");
  assert.equal(seen.notices[0].message, "A page");
});

test("a streamed video is saved by its page, and the notice says why", async () => {
  const { save, seen } = load();
  await save({ menuItemId: "video", srcUrl: "blob:https://tube.example/1234", pageUrl: "https://tube.example/watch" }, { title: "Clip" });
  assert.equal(seen.sent[0].msg.params.media, undefined);
  assert.match(seen.notices[0].message, /video itself isn't in it: it streams/);
});

test("without the native host, the notice says how to fix it", async () => {
  const { save, seen } = load({ nativeError: "No such native application us.lastra.chit" });
  await save({ menuItemId: "page", pageUrl: "https://a.example/" }, { title: "A" });
  assert.equal(seen.notices[0].title, "Couldn't reach chit");
  assert.match(seen.notices[0].message, /chit firefox install/);
});

test("chit's own error is shown", async () => {
  const { save, seen } = load({ reply: { id: 1, error: "chit isn't signed in on this computer: run `chit login`" } });
  await save({ menuItemId: "page", pageUrl: "https://a.example/" }, { title: "A" });
  assert.equal(seen.notices[0].title, "Couldn't save to chit");
  assert.match(seen.notices[0].message, /chit login/);
});

test("file names come from the address", () => {
  const { mediaName } = load();
  assert.equal(mediaName("https://a.example/p/sunset%20beach.jpg?w=800", "image"), "sunset beach.jpg");
  assert.equal(mediaName("https://a.example/", "image"), "image");
  assert.equal(mediaName("data:image/png;base64,AA==", "image"), "image");
});
