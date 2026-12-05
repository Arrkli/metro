"use strict";

const form = document.getElementById("routeForm");
const statusMessage = document.getElementById("status");
const result = document.getElementById("result");
const startBranch = document.getElementById("startBranch");
const startStation = document.getElementById("startStation");
const destinationBranch = document.getElementById("destinationBranch");
const destinationStation = document.getElementById("destinationStation");
const submitButton = document.getElementById("submitButton");
const transferInput = document.getElementById("transferMinutes");
const advanceInput = document.getElementById("advanceMinutes");
const arrivalBufferField = document.getElementById("arrivalBufferField");
let network;

const estimatedHalfMinutesPerSegment = 5;

class NoScheduledDepartureError extends Error {}

function stationName(title) {
  return title.replace(/^Станція\s+/, "").trim();
}

function cleanDisplayTitle(title) {
  return String(title)
    .replace(/\s*\((?:вихідні(?:\s+дні)?|выходные(?:\s+дни)?)\)\s*$/i, "")
    .trim();
}

function normalizePath(path) {
  return path.replace(/\/+$/, "");
}

function lineDirection(line, stationIndex, heading) {
  if (line.stations.length < 2) return 0;
  const directionText = heading.toLowerCase();
  const first = stationName(line.stations[0].title).toLowerCase();
  const last = stationName(line.stations[line.stations.length - 1].title).toLowerCase();
  if (directionText.includes(last) && stationIndex < line.stations.length - 1) return 1;
  if (directionText.includes(first) && stationIndex > 0) return -1;
  return 0;
}

function createNetwork(lines) {
  if (!Array.isArray(lines) || lines.length === 0) {
    throw new Error("В файле расписания нет линий метро.");
  }

  const nodes = [];
  const pathToNode = new Map();
  lines.forEach((line, lineIndex) => {
    if (!line.title || !Array.isArray(line.stations)) {
      throw new Error("Файл расписания имеет неверный формат.");
    }
    line.title = cleanDisplayTitle(line.title);
    line.stations.forEach((station, stationIndex) => {
      station.title = cleanDisplayTitle(station.title);
      const node = nodes.length;
      nodes.push({ lineIndex, stationIndex, station });
      pathToNode.set(normalizePath(station.pagePath), node);
    });
  });

  const transfers = nodes.map(() => []);
  nodes.forEach(({ station }, from) => {
    for (const path of station.transferPath || []) {
      const to = pathToNode.get(normalizePath(path));
      if (to === undefined || from === to) continue;
      if (!transfers[from].includes(to)) transfers[from].push(to);
      if (!transfers[to].includes(from)) transfers[to].push(from);
    }
  });
  if (nodes.length === 0) throw new Error("В расписании не найдено ни одной станции.");
  return { lines, nodes, transfers };
}

function addBranchOptions(select, lines) {
  lines.forEach((line, index) => {
    const option = document.createElement("option");
    option.value = String(index);
    option.textContent = cleanDisplayTitle(line.title);
    select.append(option);
  });
}

function addStationOptions(select, lines) {
  lines.forEach((line, lineIndex) => {
    line.stations.forEach((station, stationIndex) => {
      const option = document.createElement("option");
      option.value = `${lineIndex}:${stationIndex}`;
      option.dataset.line = String(lineIndex);
      option.textContent = cleanDisplayTitle(station.title);
      select.append(option);
    });
  });
}

function filterStations(branchSelect, stationSelect) {
  const branch = branchSelect.value;
  let firstVisible = null;
  let selectedVisible = false;
  for (const option of stationSelect.options) {
    const visible = option.dataset.line === branch;
    option.hidden = !visible;
    option.disabled = !visible;
    if (visible && firstVisible === null) firstVisible = option;
    if (visible && option.selected) selectedVisible = true;
  }
  if (!selectedVisible && firstVisible) firstVisible.selected = true;
}

function stationValue(select) {
  const [lineIndex, stationIndex] = select.value.split(":").map(Number);
  if (!Number.isInteger(lineIndex) || !Number.isInteger(stationIndex) ||
      lineIndex < 0 || lineIndex >= network.lines.length ||
      stationIndex < 0 || stationIndex >= network.lines[lineIndex].stations.length ||
      Number(select === startStation ? startBranch.value : destinationBranch.value) !== lineIndex) {
    throw new Error("Выберите станцию из выбранной ветки.");
  }
  return network.nodes.findIndex((node) =>
    node.lineIndex === lineIndex && node.stationIndex === stationIndex);
}

function findPath(start, destination) {
  const distances = Array(network.nodes.length).fill(Infinity);
  const previous = Array(network.nodes.length).fill(null);
  const visited = Array(network.nodes.length).fill(false);
  const queue = [{ node: start, cost: 0 }];
  const transferCost = network.nodes.length + 1;
  distances[start] = 0;

  while (queue.length > 0) {
    queue.sort((a, b) => a.cost - b.cost);
    const current = queue.shift();
    if (visited[current.node] || current.cost !== distances[current.node]) continue;
    if (current.node === destination) break;
    visited[current.node] = true;

    for (const next of network.transfers[current.node]) {
      relaxPath({
        kind: "transfer",
        from: current.node,
        to: next,
      }, current.cost + transferCost, distances, previous, queue);
    }

    const { lineIndex, stationIndex } = network.nodes[current.node];
    const line = network.lines[lineIndex];
    for (const direction of [-1, 1]) {
      const nextStation = stationIndex + direction;
      if (nextStation < 0 || nextStation >= line.stations.length) continue;
      const to = network.nodes.findIndex((node) =>
        node.lineIndex === lineIndex && node.stationIndex === nextStation);
      relaxPath({
        kind: "ride",
        from: current.node,
        to,
        lineIndex,
        direction,
      }, current.cost + 1, distances, previous, queue);
    }
  }

  if (!Number.isFinite(distances[destination])) {
    throw new Error("Не найден путь между выбранными станциями.");
  }
  const steps = [];
  for (let node = destination; node !== start;) {
    const step = previous[node];
    if (!step) throw new Error("Не удалось восстановить найденный маршрут.");
    steps.push(step);
    node = step.from;
  }
  steps.reverse();
  return steps;
}

function relaxPath(step, cost, distances, previous, queue) {
  if (cost >= distances[step.to]) return;
  distances[step.to] = cost;
  previous[step.to] = step;
  queue.push({ node: step.to, cost });
}

function stationTitle(node) {
  return network.nodes[node].station.title;
}

function estimateTimetablePath(steps, notBefore, transferMinutes) {
  if (!Number.isInteger(transferMinutes) || transferMinutes < 0 || transferMinutes > 60) {
    throw new Error("Время пересадки должно быть от 0 до 60 минут.");
  }
  const path = {
    stations: [],
    legs: [],
    transfers: [],
    visits: [],
    startDeparture: "",
    estimatedArrival: "",
    estimatedArrivalHalfMinutes: notBefore * 2,
  };
  let readyHalfMinutes = notBefore * 2;

  for (let index = 0; index < steps.length;) {
    const step = steps[index];
    if (path.stations.length === 0) path.stations.push(stationTitle(step.from));
    if (step.kind === "transfer") {
      path.transfers.push({ from: stationTitle(step.from), to: stationTitle(step.to) });
      path.stations.push(stationTitle(step.to));
      readyHalfMinutes += transferMinutes * 2;
      path.visits.push({
        station: stationTitle(step.to),
        time: `~${formatHalfMinute(readyHalfMinutes)}`,
        event: `Пересадка, +${transferMinutes} мин (оценка)`,
      });
      index++;
      continue;
    }

    const from = network.nodes[step.from];
    const line = network.lines[step.lineIndex];
    const leg = {
      from: stationTitle(step.from),
      to: "",
      direction: "",
      stations: [stationTitle(step.from)],
      plannedDeparture: "",
      estimatedArrival: "",
    };
    let segmentCount = 0;
    while (index < steps.length && steps[index].kind === "ride" &&
        steps[index].lineIndex === step.lineIndex && steps[index].direction === step.direction) {
      leg.to = stationTitle(steps[index].to);
      leg.stations.push(leg.to);
      path.stations.push(leg.to);
      segmentCount++;
      index++;
    }

    const station = line.stations[from.stationIndex];
    const schedule = (station.schedules || []).find((item) =>
      lineDirection(line, from.stationIndex, item.direction) === step.direction);
    if (!schedule) {
      throw new Error(`В расписании станции «${station.title}» нет нужного направления.`);
    }
    const departure = (schedule.departures || [])
      .filter((item) => item.minute * 2 >= readyHalfMinutes)
      .sort((left, right) => left.minute - right.minute)[0];
    if (!departure) {
      throw new NoScheduledDepartureError(
        `После ${formatHalfMinute(readyHalfMinutes)} на станции «${station.title}» нет подходящих отправлений.`);
    }

    leg.direction = schedule.direction;
    leg.plannedDeparture = formatDeparture(departure);
    path.visits.push({
      station: stationTitle(step.from),
      time: leg.plannedDeparture,
      event: "Отправление по расписанию",
    });
    for (let stationOffset = 1; stationOffset < leg.stations.length; stationOffset++) {
      const arrivalHalfMinutes = departure.minute * 2 + stationOffset * estimatedHalfMinutesPerSegment;
      path.visits.push({
        station: leg.stations[stationOffset],
        time: `~${formatHalfMinute(arrivalHalfMinutes)}`,
        event: "Прибытие, +2,5 мин (оценка)",
      });
    }
    readyHalfMinutes = departure.minute * 2 + segmentCount * estimatedHalfMinutesPerSegment;
    leg.estimatedArrival = formatHalfMinute(readyHalfMinutes);
    path.legs.push(leg);
    if (!path.startDeparture) path.startDeparture = leg.plannedDeparture;
  }

  if (path.legs.length === 0) throw new Error("В маршруте нет участка поездки.");
  path.estimatedArrivalHalfMinutes = readyHalfMinutes;
  path.estimatedArrival = formatHalfMinute(readyHalfMinutes);
  return path;
}

function findLatestEstimatedPath(steps, deadline, transferMinutes) {
  const earliest = estimateTimetablePath(steps, 0, transferMinutes);
  if (earliest.estimatedArrivalHalfMinutes > deadline * 2) {
    throw new Error(`Даже самый ранний расчётный маршрут прибывает позже ${formatMinute(deadline)}.`);
  }

  let latest = earliest;
  let low = 0;
  let high = deadline;
  while (low <= high) {
    const middle = low + Math.floor((high - low) / 2);
    let candidate;
    try {
      candidate = estimateTimetablePath(steps, middle, transferMinutes);
    } catch (error) {
      if (!(error instanceof NoScheduledDepartureError)) throw error;
      high = middle - 1;
      continue;
    }
    if (candidate.estimatedArrivalHalfMinutes <= deadline * 2) {
      latest = candidate;
      low = middle + 1;
    } else {
      high = middle - 1;
    }
  }
  return latest;
}

function appendText(parent, tag, text, className) {
  const element = document.createElement(tag);
  element.textContent = text;
  if (className) element.className = className;
  parent.append(element);
  return element;
}

function renderRoute(path, mode, requestedTime, transferMinutes, advanceMinutes, arrivalDeadline) {
  result.replaceChildren();
  result.hidden = false;
  appendText(result, "h2", "Ваш маршрут");
  const summary = document.createElement("div");
  summary.className = "summary";
  result.append(summary);
  appendText(summary, "p", "Путь выбран по минимальному числу пересадок, затем по числу станций.");
  appendText(summary, "p", mode === "arrive"
    ? `Цель: прибыть не позже ${requestedTime} (запас ${advanceMinutes} мин; расчётный крайний срок ${formatMinute(arrivalDeadline)}). Последнее подходящее отправление: ${path.startDeparture}.`
    : `Выехать не раньше ${requestedTime}. Ближайшее подходящее отправление: ${path.startDeparture}.`);
  appendText(summary, "p", `Ориентировочное прибытие: ~${path.estimatedArrival}.`);
  appendText(summary, "p",
    `Время на пересадку: ${transferMinutes} мин.`);
  appendText(summary, "p",
    "Оценка использует в среднем 2,5 минуты на перегон и указанное время пересадки. Фактическое время может отличаться от расчёта.",
    "warning");

  appendText(result, "h3", "Станции по маршруту");
  appendText(result, "p", path.stations.join(" → "));
  appendText(result, "h3", "Полный маршрут по времени");
  const timeline = document.createElement("table");
  const header = timeline.createTHead().insertRow();
  appendText(header, "th", "Станция");
  appendText(header, "th", "Время");
  appendText(header, "th", "Событие");
  const rows = timeline.createTBody();
  for (const visit of path.visits) {
    const row = rows.insertRow();
    appendText(row, "td", visit.station);
    appendText(row, "td", visit.time);
    appendText(row, "td", visit.event);
  }
  result.append(timeline);
  appendText(result, "h3", "Отправления по участкам");
  for (const leg of path.legs) {
    const section = document.createElement("div");
    section.className = "transfer";
    appendText(section, "p", `${leg.from} → ${leg.to}`);
    appendText(section, "p", `Направление: ${leg.direction}`);
    appendText(section, "p", `Станции: ${leg.stations.join(" → ")}`);
    appendText(section, "p", `Отправление по расписанию: ${leg.plannedDeparture}`);
    appendText(section, "p", `Ориентировочное прибытие: ~${leg.estimatedArrival}`);
    result.append(section);
  }

  if (path.transfers.length) {
    appendText(result, "h3", "Пересадки по схеме");
    for (const transfer of path.transfers) {
      appendText(result, "div", `${transfer.from} → ${transfer.to}`, "transfer");
    }
  }
  appendText(result, "p",
    "Источник содержит расписание отправлений, но не фактические интервалы движения и прибытия.",
    "note");
}

function formatDeparture(departure) {
  return `${formatMinute(departure.minute)}${departure.lastTrain ? "*" : ""}`;
}

function parseTime(value) {
  const match = /^([01]\d|2[0-3]):([0-5]\d)$/.exec(value);
  if (!match) throw new Error("Введите корректное время.");
  return Number(match[1]) * 60 + Number(match[2]);
}

function formatMinute(minute) {
  const dayOffset = Math.floor(minute / 1440);
  const clockMinute = ((minute % 1440) + 1440) % 1440;
  const formatted = `${String(Math.floor(clockMinute / 60)).padStart(2, "0")}:${String(clockMinute % 60).padStart(2, "0")}`;
  return dayOffset > 0 ? `${formatted} (+${dayOffset} день)` : formatted;
}

function formatHalfMinute(halfMinutes) {
  const dayOffset = Math.floor(halfMinutes / 2880);
  const clockHalfMinutes = halfMinutes % 2880;
  const clockMinutes = Math.floor(clockHalfMinutes / 2);
  const formatted = `${String(Math.floor(clockMinutes / 60)).padStart(2, "0")}:${String(clockMinutes % 60).padStart(2, "0")}${clockHalfMinutes % 2 ? ":30" : ""}`;
  return dayOffset > 0 ? `${formatted} (+${dayOffset} день)` : formatted;
}

function showError(message) {
  statusMessage.textContent = message;
  statusMessage.className = "status error";
}

startBranch.addEventListener("change", () => filterStations(startBranch, startStation));
destinationBranch.addEventListener("change", () => filterStations(destinationBranch, destinationStation));
document.querySelectorAll('input[name="mode"]').forEach((input) => {
  input.addEventListener("change", () => {
    const arriving = input.checked && input.value === "arrive";
    document.getElementById("time-label").textContent = input.value === "arrive"
      ? "Прибыть не позже"
      : "Выехать не раньше";
    document.getElementById("setCurrentTime").hidden = arriving;
    if (input.checked) arrivalBufferField.hidden = !arriving;
  });
});

function setCurrentTime() {
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Europe/Kyiv",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(new Date());
  const values = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  const timeInput = document.getElementById("time");
  timeInput.value = `${values.hour}:${values.minute}`;
  timeInput.dispatchEvent(new Event("input", { bubbles: true }));
  timeInput.dispatchEvent(new Event("change", { bubbles: true }));
}

document.getElementById("setCurrentTime").addEventListener("click", setCurrentTime);

form.addEventListener("submit", (event) => {
  event.preventDefault();
  try {
    const start = stationValue(startStation);
    const destination = stationValue(destinationStation);
    if (start === destination) throw new Error("Выберите разные станции отправления и назначения.");
    const requestedTime = document.getElementById("time").value;
    const requestedMinute = parseTime(requestedTime);
    const selectedMode = document.querySelector('input[name="mode"]:checked');
    const mode = selectedMode ? selectedMode.value : "depart";
    if (mode !== "depart" && mode !== "arrive") throw new Error("Выберите режим поездки.");
    const transferMinutes = Number(transferInput.value);
    if (!Number.isInteger(transferMinutes) || transferMinutes < 0 || transferMinutes > 60) {
      throw new Error("Время пересадки должно быть от 0 до 60 минут.");
    }
    const advanceMinutes = Number(advanceInput.value);
    if (!Number.isInteger(advanceMinutes) || advanceMinutes < 0 || advanceMinutes > 360) {
      throw new Error("Время прибытия заранее должно быть от 0 до 360 минут.");
    }
    const arrivalDeadline = requestedMinute - advanceMinutes;
    if (mode === "arrive" && arrivalDeadline < 0) {
      throw new Error("С учётом запаса срок прибытия не может быть раньше полуночи.");
    }
    const steps = findPath(start, destination);
    const path = mode === "arrive"
      ? findLatestEstimatedPath(steps, arrivalDeadline, transferMinutes)
      : estimateTimetablePath(steps, requestedMinute, transferMinutes);
    renderRoute(path, mode, requestedTime, transferMinutes, advanceMinutes, arrivalDeadline);
    statusMessage.textContent = "";
    statusMessage.className = "status";
  } catch (error) {
    result.hidden = true;
    showError(error instanceof Error ? error.message : "Не удалось построить маршрут.");
  }
});

async function initialize() {
  try {
    const response = await fetch("./data.json", { cache: "no-cache" });
    if (!response.ok) throw new Error(`Не удалось загрузить расписание (HTTP ${response.status}).`);
    network = createNetwork(await response.json());

    addBranchOptions(startBranch, network.lines);
    addBranchOptions(destinationBranch, network.lines);
    addStationOptions(startStation, network.lines);
    addStationOptions(destinationStation, network.lines);
    startBranch.value = "0";
    destinationBranch.value = "0";
    filterStations(startBranch, startStation);
    filterStations(destinationBranch, destinationStation);
    if (network.lines[0].stations.length > 1) {
      destinationStation.value = "0:1";
    }
    for (const select of [startBranch, startStation, destinationBranch, destinationStation]) {
      select.disabled = false;
    }
    setCurrentTime();
    submitButton.disabled = false;
    statusMessage.textContent = "Расписание загружено.";
  } catch (error) {
    showError(error instanceof Error ? error.message : "Не удалось загрузить расписание.");
    throw error;
  }
}

initialize().catch((error) => console.error("Page initialization failed:", error));
