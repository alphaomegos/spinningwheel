(() => {
  const dataElement = document.getElementById("wheel-data");
  const wheelElement = document.getElementById("wheel-body");
  const labelLayer = document.getElementById("wheel-label-layer");
  const spinForm = document.getElementById("spin-form");
  const spinButton = document.getElementById("spin-button");
  const winnerBanner = document.getElementById("winner-banner");
  const winnerNameElement = document.getElementById("winner-name");
  const historyList = document.getElementById("history-list");
  const historyEmpty = document.getElementById("history-empty");
  const historyMoreButton = document.getElementById("history-more-button");
  const totalSpinsElement = document.getElementById("stat-total-spins");
  const mostWinsElement = document.getElementById("stat-most-wins");
  const lessWinsElement = document.getElementById("stat-less-wins");
  const participantRows = Array.from(document.querySelectorAll(".participant-row"));

  if (
    !dataElement ||
    !wheelElement ||
    !labelLayer ||
    !spinForm ||
    !spinButton ||
    !winnerBanner ||
    !winnerNameElement ||
    !historyList ||
    !historyEmpty ||
    !historyMoreButton ||
    !totalSpinsElement ||
    !mostWinsElement ||
    !lessWinsElement
  ) {
    return;
  }

  let wheelData = { enabledNames: [], lastWinner: "", totalSpins: 0 };

  try {
    wheelData = JSON.parse(dataElement.textContent || "{}");
  } catch (error) {
    console.error("Failed to parse wheel data", error);
  }

  const enabledNames = Array.isArray(wheelData.enabledNames) ? wheelData.enabledNames : [];
  const lastWinner = typeof wheelData.lastWinner === "string" ? wheelData.lastWinner : "";
  let totalSpins = Number.isFinite(wheelData.totalSpins) ? wheelData.totalSpins : 0;

  const segmentColors = [
    "#22c55e",
    "#3b82f6",
    "#f59e0b",
    "#ef4444",
    "#8b5cf6",
    "#14b8a6",
    "#eab308",
    "#f97316",
    "#06b6d4",
    "#ec4899",
  ];

  const svgNS = "http://www.w3.org/2000/svg";
  let currentRotation = 0;

  renderWheel(enabledNames);
  paintParticipants();
  updateHistoryMoreButton();

  if (lastWinner) {
    alignWheelToWinner(lastWinner);
  }

  spinForm.addEventListener("submit", async (event) => {
    event.preventDefault();

    if (enabledNames.length === 0) {
      return;
    }

    spinButton.disabled = true;

    try {
      const response = await fetch("/spin", {
        method: "POST",
        headers: {
          "Accept": "application/json"
        }
      });

      if (!response.ok) {
        const message = await response.text();
        throw new Error(message || "Spin failed");
      }

      const result = await response.json();
      const winnerName = result.winnerName;
      const winnerIndex = enabledNames.indexOf(winnerName);

      if (winnerIndex === -1) {
        throw new Error("Winner is missing from the enabled list");
      }

      animateToWinner(winnerIndex, enabledNames.length, () => {
        updateWinner(winnerName);
        updateHistory(result.recentSpins || []);
        updateStats(result.totalSpins, result.mostWinsName, result.lessWinsName);
        spinButton.disabled = false;
      });
    } catch (error) {
      console.error(error);
      spinButton.disabled = false;
    }
  });

  historyMoreButton.addEventListener("click", async () => {
    const offset = historyList.querySelectorAll(".history-row").length;

    historyMoreButton.disabled = true;
    historyMoreButton.textContent = "Loading...";

    try {
      const response = await fetch(`/api/spins?offset=${offset}&limit=10`, {
        headers: {
          "Accept": "application/json"
        }
      });

      if (!response.ok) {
        const message = await response.text();
        throw new Error(message || "Load failed");
      }

      const result = await response.json();

      appendHistoryRows(Array.isArray(result.spins) ? result.spins : []);

      if (Number.isFinite(result.totalSpins)) {
        totalSpins = result.totalSpins;
      }

      updateHistoryMoreButton();
    } catch (error) {
      console.error(error);
      historyMoreButton.disabled = false;
      historyMoreButton.textContent = "Show 10 more";
    }
  });

  window.addEventListener("resize", () => {
    renderWheel(enabledNames);

    if (lastWinner) {
      alignWheelToWinner(lastWinner);
    } else {
      wheelElement.style.transition = "none";
      wheelElement.style.transform = `rotate(${currentRotation}deg)`;
      requestAnimationFrame(() => {
        wheelElement.style.transition = "";
      });
    }
  });

  function renderWheel(names) {
    labelLayer.innerHTML = "";

    if (names.length === 0) {
      wheelElement.style.background = "conic-gradient(#374151 0deg 360deg)";
      return;
    }

    const step = 360 / names.length;
    const segments = names.map((_, index) => {
      const color = segmentColors[index % segmentColors.length];
      const start = index * step;
      const end = (index + 1) * step;
      return `${color} ${start}deg ${end}deg`;
    });

    wheelElement.style.background = `conic-gradient(${segments.join(", ")})`;

    const wheelSize = wheelElement.clientWidth;
    const center = wheelSize / 2;
    const textRadius = wheelSize * 0.355;
    const fontSize = names.length >= 18 ? 10 : names.length >= 14 ? 11 : 12;
    const maxChars = names.length >= 18 ? 10 : 12;

    const svg = document.createElementNS(svgNS, "svg");
    svg.setAttribute("class", "wheel-label-svg");
    svg.setAttribute("viewBox", `0 0 ${wheelSize} ${wheelSize}`);

    names.forEach((rawName, index) => {
      const name = shortenName(rawName, maxChars);
      const centerAngle = index * step + step / 2;
      const theta = (centerAngle - 90) * Math.PI / 180;

      const x = center + Math.cos(theta) * textRadius;
      const y = center + Math.sin(theta) * textRadius;

      const text = document.createElementNS(svgNS, "text");
      text.setAttribute("class", "wheel-label-text");
      text.setAttribute("x", x.toFixed(2));
      text.setAttribute("y", y.toFixed(2));
      text.setAttribute("font-size", `${fontSize}px`);
      text.setAttribute("transform", `rotate(${centerAngle - 90} ${x.toFixed(2)} ${y.toFixed(2)})`);
      text.textContent = name;

      svg.appendChild(text);
    });

    labelLayer.appendChild(svg);
  }

  function shortenName(name, maxChars) {
    if (name.length <= maxChars) {
      return name;
    }

    const parts = name.split(" ");
    if (parts.length >= 2) {
      return `${parts[0]} ${parts[1]}`;
    }

    return name.slice(0, maxChars);
  }

  function paintParticipants() {
    let activeIndex = 0;

    for (const row of participantRows) {
      if (row.classList.contains("is-disabled")) {
        row.style.removeProperty("--participant-accent");
        continue;
      }

      row.style.setProperty("--participant-accent", segmentColors[activeIndex % segmentColors.length]);
      activeIndex += 1;
    }
  }

  function baseRotationForWinner(index, total) {
    const step = 360 / total;
    const centerAngle = index * step + step / 2;
    return mod(360 - centerAngle, 360);
  }

  function alignWheelToWinner(winnerName) {
    const winnerIndex = enabledNames.indexOf(winnerName);
    if (winnerIndex === -1) {
      return;
    }

    currentRotation = baseRotationForWinner(winnerIndex, enabledNames.length);
    wheelElement.style.transition = "none";
    wheelElement.style.transform = `rotate(${currentRotation}deg)`;

    requestAnimationFrame(() => {
      wheelElement.style.transition = "";
    });
  }

  function animateToWinner(index, total, onDone) {
    const targetNormalized = baseRotationForWinner(index, total);
    const normalizedCurrent = mod(currentRotation, 360);
    const delta = mod(targetNormalized - normalizedCurrent, 360);
    const finalRotation = currentRotation + 360 * 6 + delta;

    wheelElement.style.transition = "transform 5200ms cubic-bezier(0.12, 0.9, 0.18, 1)";
    requestAnimationFrame(() => {
      wheelElement.style.transform = `rotate(${finalRotation}deg)`;
    });

    wheelElement.addEventListener("transitionend", () => {
      currentRotation = finalRotation;
      onDone();
    }, { once: true });
  }

  function updateWinner(name) {
    winnerBanner.classList.remove("is-hidden");
    winnerNameElement.textContent = name;
  }

  function updateHistory(spins) {
    historyList.innerHTML = "";

    if (!Array.isArray(spins) || spins.length === 0) {
      historyList.classList.add("is-hidden");
      historyEmpty.classList.remove("is-hidden");
      updateHistoryMoreButton();
      return;
    }

    historyList.classList.remove("is-hidden");
    historyEmpty.classList.add("is-hidden");
    appendHistoryRows(spins);
    updateHistoryMoreButton();
  }

  function appendHistoryRows(spins) {
    if (!Array.isArray(spins) || spins.length === 0) {
      return;
    }

    historyList.classList.remove("is-hidden");
    historyEmpty.classList.add("is-hidden");

    for (const spin of spins) {
      const row = document.createElement("div");
      row.className = "history-row";

      const name = document.createElement("span");
      name.className = "history-name";
      name.textContent = spin.employeeName || "";

      const time = document.createElement("span");
      time.className = "history-time";
      time.textContent = spin.createdAt || "";

      row.appendChild(name);
      row.appendChild(time);
      historyList.appendChild(row);
    }
  }

  function updateStats(nextTotalSpins, mostWinsName, lessWinsName) {
    totalSpins = Number.isFinite(nextTotalSpins) ? nextTotalSpins : totalSpins;
    totalSpinsElement.textContent = `total ${totalSpins} spins`;
    mostWinsElement.textContent = mostWinsName || "—";
    lessWinsElement.textContent = lessWinsName || "—";
    updateHistoryMoreButton();
  }

  function updateHistoryMoreButton() {
    const loaded = historyList.querySelectorAll(".history-row").length;
    const shouldShow = totalSpins > loaded;

    historyMoreButton.classList.toggle("is-hidden", !shouldShow);
    historyMoreButton.disabled = false;
    historyMoreButton.textContent = "Show 10 more";
  }

  function mod(value, divisor) {
    return ((value % divisor) + divisor) % divisor;
  }
})();
