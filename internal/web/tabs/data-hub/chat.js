// The chat panel. Sends a question to the web app and shows the answer as it
// arrives: one JSON event a line, listed in internal/chat/chat.go. Everything
// goes on the page as text, never as HTML. Uses el() from app.js.

const chatLog = document.getElementById("chat-log");
const chatForm = document.getElementById("chat-form");
const chatInput = document.getElementById("chat-input");
const chatSend = document.getElementById("chat-send");
const chatStatus = document.getElementById("chat-status");

// The chat's ID, from the web app's first answer. Only kept here, so
// refreshing the page starts a new chat.
let chatID = "";

// Stops the answer that's being written, if there is one.
let chatAbort = null;

function setChatStatus(text, isError) {
  chatStatus.textContent = text;
  chatStatus.classList.toggle("error", isError);
}

// Adds node to a message, keeping the newest text in view unless the reader
// has scrolled up.
function chatAppend(parent, node) {
  const atEnd = chatLog.scrollHeight - chatLog.scrollTop - chatLog.clientHeight < 40;
  parent.append(node);
  if (atEnd) {
    chatLog.scrollTop = chatLog.scrollHeight;
  }
}

// A query Claude ran, folded up.
function queryBox(e) {
  const hasVariables = Object.keys(e.variables ?? {}).length > 0;
  const text = hasVariables ? `${e.query}\n\n${JSON.stringify(e.variables, null, 2)}` : e.query;
  return el("details", { class: "chat-query" },
    el("summary", {}, `${e.history ? "History query" : "Query"} ${e.n}: `, el("span", {}, "running…")),
    el("pre", {}, text),
  );
}

// Calls onEvent with each line of the response, as it arrives.
async function readEvents(res, onEvent) {
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let rest = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      return;
    }
    const lines = (rest + value).split("\n");
    rest = lines.pop();
    for (const line of lines) {
      onEvent(JSON.parse(line));
    }
  }
}

async function ask(question) {
  const abort = new AbortController();
  chatAbort = abort;
  chatSend.disabled = true;
  setChatStatus("Thinking…", false);

  const role = document.querySelector("#chat-role input:checked").value;
  const answer = el("div", { class: "chat-answer" });
  chatLog.append(el("p", { class: "chat-question" }, el("span", { class: "chat-asked-as" }, role), question), answer);
  chatLog.scrollTop = chatLog.scrollHeight;

  const queries = {};
  let paragraph = null; // the text being written, until a query interrupts it
  let failure = null;
  let finished = false;
  try {
    const res = await fetch("/api/chat", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        chat: chatID,
        question,
        role,
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      }),
      signal: abort.signal,
    });
    if (!res.ok) {
      // The web app's own refusals are plain text, written for the page.
      if (res.status === 404) {
        chatID = "";
      }
      const own = [400, 404, 409, 503].includes(res.status) && res.headers.get("Content-Type")?.startsWith("text/plain");
      throw new Error((own && (await res.text()).trim()) || `Couldn't ask: ${res.status} ${res.statusText}`);
    }
    await readEvents(res, (e) => {
      switch (e.type) {
        case "chat":
          chatID = e.chat;
          break;
        case "text":
          if (!paragraph) {
            paragraph = el("p", {});
            answer.append(paragraph);
          }
          // The gap between two pieces of text is only needed within one.
          chatAppend(paragraph, paragraph.textContent ? e.text : e.text.trimStart());
          setChatStatus("Answering…", false);
          break;
        case "query":
          paragraph = null;
          queries[e.n] = queryBox(e);
          chatAppend(answer, queries[e.n]);
          setChatStatus(e.history ? "Reading the audit trail…" : "Querying the graph…", false);
          break;
        case "result": {
          const state = queries[e.n].querySelector("summary span");
          state.textContent = e.refused ? "Refused" : e.error ? "failed" : "done";
          state.classList.toggle("refused", Boolean(e.refused));
          if (e.error) {
            queries[e.n].append(el("pre", { class: "error" }, e.error));
          }
          setChatStatus("Thinking…", false);
          break;
        }
        case "error":
          failure = e.text;
          break;
        case "done":
          finished = true;
          break;
      }
    });
    if (failure || !finished) {
      throw new Error(failure || "The connection was lost before the answer finished. Try asking again.");
    }
    setChatStatus("", false);
  } catch (err) {
    // After New chat there's nothing left to report on.
    if (!abort.signal.aborted) {
      setChatStatus(err.message, true);
    }
  } finally {
    // New chat may have been pressed, and another question asked, meanwhile.
    if (chatAbort === abort) {
      chatAbort = null;
      chatSend.disabled = false;
    }
  }
}

chatForm.addEventListener("submit", (event) => {
  event.preventDefault();
  const question = chatInput.value.trim();
  if (question && !chatAbort) {
    chatInput.value = "";
    ask(question);
  }
});

// Enter asks, and Shift+Enter starts a new line. Not while an input method is
// still composing a word, where Enter picks it.
chatInput.addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    chatForm.requestSubmit();
  }
});

document.getElementById("chat-new").addEventListener("click", () => {
  chatAbort?.abort();
  chatAbort = null;
  chatID = "";
  chatLog.replaceChildren();
  chatSend.disabled = false;
  setChatStatus("", false);
  chatInput.focus();
});
