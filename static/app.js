"use strict";

const minutesBetweenStations = 2;
const minutesForTransfer = 5;
const form = document.getElementById("routeForm");
const statusMessage = document.getElementById("status");
const result = document.getElementById("result");
const startBranch = document.getElementById("startBranch");
const startStation = document.getElementById("startStation");
const destinationBranch = document.getElementById("destinationBranch");
const destinationStation = document.getElementById("destinationStation");
const advanceField = document.getElementById("advanceField");
const advanceInput = document.getElementById("advanceMinutes");
const submitButton = document.getElementById("submitButton");
let network;

class NoRouteError extends Error {}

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

function nextDeparture(departures, notBefore) {
  return departures.find((departure) => departure.minute >= notBefore) || null;
}

function findRoute(start, destination, startMinute) {
  const distances = Array(network.nodes.length).fill(Infinity);
  const previous = Array(network.nodes.length).fill(null);
  const visited = Array(network.nodes.length).fill(false);
  distances[start] = startMinute;
  const queue = [{ node: start, time: startMinute }];

  while (queue.length > 0) {
    queue.sort((a, b) => a.time - b.time);
    const current = queue.shift();
    if (visited[current.node] || current.time !== distances[current.node]) continue;
    if (current.node === destination) break;
    visited[current.node] = true;

    for (const next of network.transfers[current.node]) {
      relax(current.node, next, {
        kind: "transfer",
        from: current.node,
        to: next,
        startMinute: current.time,
        endMinute: current.time + minutesForTransfer,
      }, current.time + minutesForTransfer, distances, previous, queue);
    }

    const { lineIndex, stationIndex } = network.nodes[current.node];
    const line = network.lines[lineIndex];
    const station = line.stations[stationIndex];
    for (const schedule of station.schedules || []) {
      const direction = lineDirection(line, stationIndex, schedule.direction);
      if (direction === 0) continue;
      const departure = nextDeparture(schedule.departures || [], current.time);
      if (!departure) continue;
      for (let targetIndex = stationIndex + direction;
        targetIndex >= 0 && targetIndex < line.stations.length;
        targetIndex += direction) {
        const to = network.nodes.findIndex((node) =>
          node.lineIndex === lineIndex && node.stationIndex === targetIndex);
        const arrival = departure.minute + Math.abs(targetIndex - stationIndex) * minutesBetweenStations;
        relax(current.node, to, {
          kind: "ride",
          from: current.node,
          to,
          lineIndex,
          fromIndex: stationIndex,
          toIndex: targetIndex,
          direction,
          startMinute: departure.minute,
          endMinute: arrival,
          train: departure,
        }, arrival, distances, previous, queue);
      }
    }
  }

  if (!Number.isFinite(distances[destination])) {
    throw new NoRouteError(`Не удалось найти маршрут с отправлением не раньше ${formatMinute(startMinute)}. Возможно, поезда на сегодня уже не ходят.`);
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

function relax(from, to, step, arrival, distances, previous, queue) {
  if (arrival >= distances[to]) return;
  distances[to] = arrival;
  previous[to] = { ...step, from };
  queue.push({ node: to, time: arrival });
}

function routeArrival(steps) {
  return steps.length ? steps[steps.length - 1].endMinute : 0;
}

function findLatestRoute(start, destination, deadline) {
  if (deadline < 0) {
    throw new Error("Время прибытия с указанным запасом оказалось раньше полуночи.");
  }
  let steps = findRoute(start, destination, 0);
  if (routeArrival(steps) > deadline) {
    throw new Error(`Даже самый ранний маршрут прибывает позже ${formatMinute(deadline)}.`);
  }

  let bestStart = 0;
  let low = 0;
  let high = deadline;
  while (low <= high) {
    const middle = low + Math.floor((high - low) / 2);
    try {
      const candidate = findRoute(start, destination, middle);
      if (routeArrival(candidate) <= deadline) {
        bestStart = middle;
        steps = candidate;
        low = middle + 1;
      } else {
        high = middle - 1;
      }
    } catch (error) {
      if (!(error instanceof NoRouteError)) throw error;
      high = middle - 1;
    }
  }
  return { steps, startMinute: bestStart };
}

function formatMinute(minute) {
  const dayOffset = Math.floor(minute / 1440);
  const clockMinute = ((minute % 1440) + 1440) % 1440;
  const formatted = `${String(Math.floor(clockMinute / 60)).padStart(2, "0")}:${String(clockMinute % 60).padStart(2, "0")}`;
  return dayOffset > 0 ? `${formatted} (+${dayOffset} день)` : formatted;
}

function stationTitle(node) {
  return network.nodes[node].station.title;
}

function buildVisits(steps, start, startMinute, arriving) {
  const visits = [{ node: start }];
  if (arriving) Object.assign(visits[0], { arrival: startMinute, hasArrival: true });
  let hasLastTrain = false;

  for (const step of steps) {
    const current = visits[visits.length - 1];
    if (step.kind === "transfer") {
      Object.assign(current, { departure: step.startMinute, hasDeparture: true, departureByWalk: true });
      visits.push({
        node: step.to,
        arrival: step.endMinute,
        hasArrival: true,
        arrivalEstimated: true,
      });
      continue;
    }

    Object.assign(current, {
      departure: step.startMinute,
      hasDeparture: true,
      departureByWalk: false,
      train: step.train,
    });
    for (let stationIndex = step.fromIndex + step.direction;; stationIndex += step.direction) {
      const node = network.nodes.findIndex((item) =>
        item.lineIndex === step.lineIndex && item.stationIndex === stationIndex);
      const arrival = step.startMinute + Math.abs(stationIndex - step.fromIndex) * minutesBetweenStations;
      const visit = { node, arrival, hasArrival: true, arrivalEstimated: true };
      if (stationIndex !== step.toIndex) {
        visit.departure = arrival;
        visit.hasDeparture = true;
        visit.departureEstimate = true;
      }
      visits.push(visit);
      if (stationIndex === step.toIndex) break;
    }
    if (step.train.lastTrain) hasLastTrain = true;
  }
  return { visits, hasLastTrain };
}

function appendText(parent, tag, text, className) {
  const element = document.createElement(tag);
  element.textContent = text;
  if (className) element.className = className;
  parent.append(element);
  return element;
}

function renderRoute(steps, start, startMinute, mode, requestedMinute, advanceMinutes) {
  const { visits, hasLastTrain } = buildVisits(steps, start, startMinute, mode === "arrive");
  result.replaceChildren();
  result.hidden = false;
  appendText(result, "h2", "Ваш маршрут");
  const summary = document.createElement("div");
  summary.className = "summary";
  result.append(summary);

  if (mode === "arrive") {
    const deadline = requestedMinute - advanceMinutes;
    appendText(summary, "p",
      `Прибытие к ${formatMinute(requestedMinute)} с запасом ${advanceMinutes} мин: маршрут должен закончиться не позже ${formatMinute(deadline)}.`);
    appendText(summary, "p", `Будьте на начальной станции не позже ${formatMinute(startMinute)}.`);
  } else {
    appendText(summary, "p", `Ищем маршрут с отправлением не раньше ${formatMinute(startMinute)}.`);
  }
  appendText(summary, "p", `Ожидаемое прибытие: ~${formatMinute(routeArrival(steps))}`);

  if (mode === "depart" && steps.length && steps[0].kind === "ride" &&
      steps[0].from === start && steps[0].startMinute > startMinute) {
    appendText(summary, "p", `На заданное время поезда нет; ближайший подходящий отправляется в ${formatDeparture(steps[0].train)}.`, "warning");
  }

  const table = document.createElement("table");
  const head = table.createTHead().insertRow();
  for (const title of ["Станция", "Прибытие", "Отправление"]) {
    appendText(head, "th", title);
  }
  const body = table.createTBody();
  for (const visit of visits) {
    const row = body.insertRow();
    appendText(row, "td", stationTitle(visit.node));
    appendText(row, "td", visit.hasArrival ?
      `${visit.arrivalEstimated ? "~" : ""}${formatMinute(visit.arrival)}` : "—");
    let departure = "—";
    if (visit.hasDeparture) {
      if (visit.departureByWalk) departure = `Начало пересадки ${formatMinute(visit.departure)}`;
      else if (visit.departureEstimate) departure = `~${formatMinute(visit.departure)} (оценка)`;
      else {
        departure = formatDeparture(visit.train);
        if (visit.hasArrival && visit.departure > visit.arrival) {
          departure += ` (ожидание ${visit.departure - visit.arrival} мин)`;
        }
      }
    }
    appendText(row, "td", departure);
  }
  result.append(table);

  for (const step of steps) {
    if (step.kind === "transfer") {
      appendText(result, "div",
        `Пересадка: ${stationTitle(step.from)} → ${stationTitle(step.to)}; ${formatMinute(step.startMinute)}–${formatMinute(step.endMinute)} (около 5 минут).`,
        "transfer");
    }
  }
  if (hasLastTrain) {
    appendText(result, "p", "* Последний поезд: входы на станции закрываются в 22:00, приходите заранее.", "warning");
  }
}

function formatDeparture(departure) {
  return `${formatMinute(departure.minute)}${departure.lastTrain ? "*" : ""}`;
}

function parseTime(value) {
  const match = /^([01]\d|2[0-3]):([0-5]\d)$/.exec(value);
  if (!match) throw new Error("Введите корректное время.");
  return Number(match[1]) * 60 + Number(match[2]);
}

function showError(message) {
  statusMessage.textContent = message;
  statusMessage.className = "status error";
}

form.addEventListener("change", (event) => {
  if (event.target.name === "mode") {
    advanceField.hidden = event.target.value !== "arrive";
  }
});

startBranch.addEventListener("change", () => filterStations(startBranch, startStation));
destinationBranch.addEventListener("change", () => filterStations(destinationBranch, destinationStation));

form.addEventListener("submit", (event) => {
  event.preventDefault();
  try {
    const start = stationValue(startStation);
    const destination = stationValue(destinationStation);
    if (start === destination) throw new Error("Выберите разные станции отправления и назначения.");
    const inputMinute = parseTime(document.getElementById("time").value);
    const mode = form.elements.mode.value;
    const advanceMinutes = Number(advanceInput.value || 0);
    let steps;
    let startMinute = inputMinute;
    if (mode === "arrive") {
      if (!Number.isInteger(advanceMinutes) || advanceMinutes < 0 || advanceMinutes > 360) {
        throw new Error("Запас времени должен быть от 0 до 360 минут.");
      }
      const latest = findLatestRoute(start, destination, inputMinute - advanceMinutes);
      steps = latest.steps;
      startMinute = latest.startMinute;
    } else {
      steps = findRoute(start, destination, inputMinute);
    }
    renderRoute(steps, start, startMinute, mode, inputMinute, advanceMinutes);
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
