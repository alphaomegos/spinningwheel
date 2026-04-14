(() => {
  const dataElement = document.getElementById("wheel-data");
  const wheelElement = document.getElementById("wheel-body");
  const labelLayer = document.getElementById("wheel-label-layer");
  const spinForm = document.getElementById("spin-form");
  const spinButton = document.getElementById("spin-button");
  const helperElement = document.getElementById("spin-helper");
  const winnerBanner = document.getElementById("winner-banner");
  const winnerNameElement = document.getElementById("winner-name");
  const historyList = document.getElementById("history-list");
  const historyEmpty = document.getElementById("history-empty");
  const totalSpinsElement = document.getElementById("stat-total-spins");
  const mostWinsElement = document.getElementById("stat-most-wins");
  const lessWinsElement = document.getElementById("stat-less-wins");

  if (
    !dataElement ||
    !wheelElement ||
    !labelLayer ||
    !spinForm ||
    !spinButton ||
    !helperElement ||
    !winnerBanner ||
    !winnerNameElement ||
    !historyList ||
    !historyEmpty ||
    !totalSpinsElement ||
    !mostWinsElement ||
    !lessWinsElement
  ) {
    return;
  }

  let wheelData = { enabledNames: [], lastWinner: "" };

  try {
    wheelData = JSON.parse(dataElement.textContent || "{}");
  } catch (error) {
    console.error("Failed to parse wheel data", error);
  }

  const enabledNames = Array.isArray(wheelData.enabledNames) ? wheelData.enabledNames : [];
  const lastWinner = typeof wheelData.lastWinner === "string" ? wheelData.lastWinner : "";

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

  let currentRotation = 0;

  renderWheel(enabledNames);

  if (lastWinner) {
    alignWheelToWinner(lastWinner);
  }

  spinForm.addEventListener("submit", async (event) => {
    event.preventDefault();

    if (enabledNames.length === 0) {
      helperElement.textContent = "No enabled participants.";
      return;
    }

    spinButton.disabled = true;
    helperElement.textContent = "Spinning...";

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
        helperElement.textContent = `Winner: ${winnerName}`;
        spinButton.disabled = false;
      });
    } catch (error) {
      console.error(error);
      helperElement.textContent = "Spin failed. Please try again.";
      spinButton.disabled = false;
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
    const labelRadius = wheelSize * 0.34;
    const labelWidth = Math.max(58, Math.min(78, Math.floor(wheelSize * 0.19)));

    names.forEach((name, index) => {
      const centerAngle = index * step + step / 2;
      const label = document.createElement("div");
      label.className = "wheel-label";
      label.style.width = `${labelWidth}px`;
      label.style.marginLeft = `${-labelWidth / 2}px`;
      label.style.transform = `translate(-50%, -50%) rotate(${centerAngle}deg) translateY(-${labelRadius}px) rotate(-${centerAngle}deg)`;
      label.textContent = name;
      labelLayer.appendChild(label);
    });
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

  function updateStats(totalSpins, mostWinsName, lessWinsName) {
    totalSpinsElement.textContent = `total ${totalSpins} spins`;
    mostWinsElement.textContent = mostWinsName || "—";
    lessWinsElement.textContent = lessWinsName || "—";
  }

  function mod(value, divisor) {
    return ((value % divisor) + divisor) % divisor;
  }
})();
