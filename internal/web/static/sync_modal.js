// Drives the "Synchroniser" button: opens the native <dialog> modal,
// then streams /admin/sync-handsets' response body incrementally
// (fetch + ReadableStream, no framework, no WebSocket/SSE) appending
// each flushed chunk to the modal's log as it arrives - a real,
// live-updating progress view rather than a spinner-then-final-result.
document.getElementById("sync-button").addEventListener("click", function () {
  var modal = document.getElementById("sync-modal");
  var log = document.getElementById("sync-log");
  log.textContent = "";
  modal.showModal();

  fetch("/admin/sync-handsets", { method: "POST" })
    .then(function (response) {
      var reader = response.body.getReader();
      var decoder = new TextDecoder();
      function pump() {
        return reader.read().then(function (result) {
          if (result.done) {
            return;
          }
          log.textContent += decoder.decode(result.value, { stream: true });
          log.scrollTop = log.scrollHeight;
          return pump();
        });
      }
      return pump();
    })
    .catch(function (err) {
      log.textContent += "\nErreur : " + err;
    });
});

document.getElementById("sync-close").addEventListener("click", function () {
  document.getElementById("sync-modal").close();
});
