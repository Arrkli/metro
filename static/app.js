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
let network;

const scheduledDeparturesToShow = 5;

function stationName(title) {
  return title.replace(/^Станція\s+/, "").trim();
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
    line.stations.forEach((station, stationIndex) => {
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
    option.textContent = line.title;
    select.append(option);
  });
}

function addStationOptions(select, lines) {
  lines.forEach((line, lineIndex) => {
    line.stations.forEach((station, stationIndex) => {
      const option = document.createElement("option");
      option.value = `${lineIndex}:${stationIndex}`;
      option.dataset.line = String(lineIndex);
      option.textContent = station.title;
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

function buildTimetablePath(steps, notBefore) {
  const path = { stations: [], legs: [], transfers: [] };
  for (let index = 0; index < steps.length;) {
    const step = steps[index];
    if (path.stations.length === 0) path.stations.push(stationTitle(step.from));
    if (step.kind === "transfer") {
      path.transfers.push({ from: stationTitle(step.from), to: stationTitle(step.to) });
      path.stations.push(stationTitle(step.to));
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
      departures: [],
    };
    while (index < steps.length && steps[index].kind === "ride" &&
        steps[index].lineIndex === step.lineIndex && steps[index].direction === step.direction) {
      leg.to = stationTitle(steps[index].to);
      leg.stations.push(leg.to);
      path.stations.push(leg.to);
      index++;
    }

    const station = line.stations[from.stationIndex];
    const schedule = (station.schedules || []).find((item) =>
      lineDirection(line, from.stationIndex, item.direction) === step.direction);
    if (!schedule) {
      throw new Error(`В расписании станции «${station.title}» нет нужного направления.`);
    }
    leg.direction = schedule.direction;
    leg.departures = (schedule.departures || [])
      .filter((departure) => departure.minute >= notBefore)
      .slice(0, scheduledDeparturesToShow)
      .map(formatDeparture);
    path.legs.push(leg);
  }
  return path;
}

function appendText(parent, tag, text, className) {
  const element = document.createElement(tag);
  element.textContent = text;
  if (className) element.className = className;
  parent.append(element);
  return element;
}

function renderRoute(path, notBefore, transferMinutes) {
  result.replaceChildren();
  result.hidden = false;
  appendText(result, "h2", "Ваш маршрут");
  const summary = document.createElement("div");
  summary.className = "summary";
  result.append(summary);
  appendText(summary, "p", `Показаны ближайшие отправления из расписания после ${notBefore}.`);
  appendText(summary, "p", "Путь выбран по минимальному числу пересадок, затем по числу станций.");
  appendText(summary, "p",
    `Ваш запас на пересадку: ${transferMinutes} мин (не проверяется по расписанию).`);
  appendText(summary, "p",
    "Время прибытия и возможность успеть на пересадку не рассчитываются: этих данных нет в расписании.",
    "warning");

  appendText(result, "h3", "Станции по маршруту");
  appendText(result, "p", path.stations.join(" → "));
  appendText(result, "h3", "Отправления по участкам");
  for (const leg of path.legs) {
    const section = document.createElement("div");
    section.className = "transfer";
    appendText(section, "p", `${leg.from} → ${leg.to}`);
    appendText(section, "p", `Направление: ${leg.direction}`);
    appendText(section, "p", `Станции: ${leg.stations.join(" → ")}`);
    appendText(section, "p", `Ближайшие отправления: ${
      leg.departures.length ? leg.departures.join(", ") : "после выбранного времени отправлений нет"
    }`);
    result.append(section);
  }

  if (path.transfers.length) {
    appendText(result, "h3", "Пересадки по схеме (без проверки времени)");
    for (const transfer of path.transfers) {
      appendText(result, "div", `${transfer.from} → ${transfer.to}`, "transfer");
    }
  }
  appendText(result, "p",
    "Отправления приведены отдельно для каждого участка. Их соответствие одному непрерывному маршруту не проверяется.",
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

function showError(message) {
  statusMessage.textContent = message;
  statusMessage.className = "status error";
}

startBranch.addEventListener("change", () => filterStations(startBranch, startStation));
destinationBranch.addEventListener("change", () => filterStations(destinationBranch, destinationStation));

form.addEventListener("submit", (event) => {
  event.preventDefault();
  try {
    const start = stationValue(startStation);
    const destination = stationValue(destinationStation);
    if (start === destination) throw new Error("Выберите разные станции отправления и назначения.");
    const notBefore = document.getElementById("time").value;
    const transferMinutes = Number(transferInput.value);
    if (!Number.isInteger(transferMinutes) || transferMinutes < 0 || transferMinutes > 60) {
      throw new Error("Время пересадки должно быть от 0 до 60 минут.");
    }
    const path = buildTimetablePath(findPath(start, destination), parseTime(notBefore));
    renderRoute(path, notBefore, transferMinutes);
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
    document.getElementById("time").value = new Intl.DateTimeFormat("en-GB", {
      timeZone: "Europe/Kyiv",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }).format(new Date());
    submitButton.disabled = false;
    statusMessage.textContent = "Расписание загружено.";
  } catch (error) {
    showError(error instanceof Error ? error.message : "Не удалось загрузить расписание.");
    throw error;
  }
}

initialize().catch((error) => console.error("Page initialization failed:", error));
