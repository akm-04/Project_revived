"use strict";

// Inline SVG charts for the client bench: no library, no CDN, no network. The
// page passes plain rows and gets one accessible <svg> back. Text uses
// currentColor so the Tabler light and dark themes keep it readable.

const namespace = "http://www.w3.org/2000/svg";
const seriesColors = ["#206bc4", "#f59f00", "#2fb344", "#d63939", "#ae3ec9"];

function svgElement(name, attributes) {
  const element = document.createElementNS(namespace, name);
  for (const [key, value] of Object.entries(attributes)) {
    element.setAttribute(key, String(value));
  }
  return element;
}

function chartFrame(label, width, height) {
  const svg = svgElement("svg", {
    viewBox: "0 0 " + width + " " + height,
    width: "100%",
    height: String(height),
    role: "img",
    "aria-label": label,
    class: "gxb-chart",
  });
  return svg;
}

function numeric(value) {
  return Number.isFinite(Number(value)) ? Number(value) : 0;
}

function extent(rows) {
  let maximum = 0;
  for (const row of rows) {
    maximum = Math.max(maximum, numeric(row.value));
  }
  return maximum;
}

// niceMaximum rounds an axis top up to 1, 2, 2.5 or 5 times a power of ten, so
// the gridline labels stay short.
function niceMaximum(value) {
  if (!Number.isFinite(value) || value <= 0) {
    return 1;
  }
  const magnitude = Math.pow(10, Math.floor(Math.log10(value)));
  for (const step of [1, 2, 2.5, 5, 10]) {
    if (step * magnitude >= value) {
      return step * magnitude;
    }
  }
  return 10 * magnitude;
}

function compactNumber(value) {
  const number = numeric(value);
  if (number >= 1000) {
    return (number / 1000).toFixed(number >= 10000 ? 0 : 1) + "k";
  }
  if (Math.abs(number) < 10 && !Number.isInteger(number)) {
    return String(Number(number.toFixed(2)));
  }
  return String(Math.round(number));
}

function axisLabel(text, x, y, anchor) {
  const label = svgElement("text", { x: x, y: y, "text-anchor": anchor || "middle", "font-size": "11", fill: "currentColor", opacity: "0.8" });
  label.textContent = text;
  return label;
}

function gridLine(svg, x1, y1, x2, y2) {
  svg.append(svgElement("line", { x1: x1, y1: y1, x2: x2, y2: y2, stroke: "currentColor", "stroke-width": 1, opacity: "0.15" }));
}

function legend(svg, items, x, y, width) {
  let cursor = x;
  let line = y;
  for (const item of items) {
    const estimated = 18 + item.label.length * 6.2;
    if (cursor + estimated > x + width && cursor > x) {
      cursor = x;
      line += 15;
    }
    svg.append(svgElement("rect", { x: cursor, y: line - 9, width: 10, height: 10, rx: 2, fill: item.color }));
    const text = svgElement("text", { x: cursor + 14, y: line, "font-size": "11", fill: "currentColor" });
    text.textContent = item.label;
    svg.append(text);
    cursor += estimated;
  }
}

// barChart draws one bar per row with its label underneath and its value above.
// X labels thin themselves so a run history of 20 never overlaps.
export function barChart(rows, options) {
  const settings = options || {};
  const data = Array.isArray(rows) ? rows : [];
  const width = settings.width || 520;
  const height = settings.height || 190;
  const svg = chartFrame(settings.label || "Bar chart", width, height);
  if (data.length === 0) {
    svg.append(axisLabel("no sample", width / 2, height / 2));
    return svg;
  }
  const left = 46;
  const right = 12;
  const top = 18;
  const bottom = 42;
  const plotWidth = width - left - right;
  const plotHeight = height - top - bottom;
  const maximum = niceMaximum(extent(data));
  for (let step = 0; step <= 4; step += 1) {
    const value = (maximum * step) / 4;
    const y = top + plotHeight - (plotHeight * step) / 4;
    gridLine(svg, left, y, left + plotWidth, y);
    svg.append(axisLabel(compactNumber(value), left - 6, y + 4, "end"));
  }
  const slot = plotWidth / data.length;
  const barWidth = Math.max(4, slot * 0.62);
  const showValue = data.length <= 12;
  const labelStep = Math.max(1, Math.ceil(data.length / Math.max(2, Math.floor(plotWidth / 72))));
  const labelIndexes = [];
  for (let index = 0; index < data.length; index += labelStep) {
    labelIndexes.push(index);
  }
  const last = data.length - 1;
  if (labelIndexes[labelIndexes.length - 1] !== last) {
    if (last - labelIndexes[labelIndexes.length - 1] < labelStep * 0.6) {
      labelIndexes.pop();
    }
    labelIndexes.push(last);
  }
  const labelled = new Set(labelIndexes);
  data.forEach((row, index) => {
    const value = Math.max(0, numeric(row.value));
    const barHeight = (value / maximum) * plotHeight;
    const x = left + index * slot + (slot - barWidth) / 2;
    const y = top + plotHeight - barHeight;
    const bar = svgElement("rect", { x: x, y: y, width: barWidth, height: Math.max(1, barHeight), rx: 2, fill: settings.color || seriesColors[0] });
    const title = svgElement("title", {});
    title.textContent = row.label + ": " + value;
    bar.append(title);
    svg.append(bar);
    if (showValue && value > 0) {
      svg.append(axisLabel(compactNumber(value), x + barWidth / 2, Math.max(10, y - 4)));
    }
    if (labelled.has(index)) {
      const anchor = index === 0 ? "start" : index === last ? "end" : "middle";
      const x2 = index === 0 ? left : index === last ? left + plotWidth : x + barWidth / 2;
      svg.append(axisLabel(row.label, x2, top + plotHeight + 16, anchor));
    }
  });
  return svg;
}

// lineChart draws one or more series over a shared x axis. A point carries its
// battle number in x and its milliseconds in y; the first and last x labels are
// anchored inward so they never leave the frame.
export function lineChart(series, options) {
  const settings = options || {};
  const width = settings.width || 1000;
  const height = settings.height || 340;
  const svg = chartFrame(settings.label || "Line chart", width, height);
  const readable = (Array.isArray(series) ? series : [])
    .map((item, index) => ({
      label: item.label || "Series " + (index + 1),
      color: item.color || seriesColors[index % seriesColors.length],
      points: (Array.isArray(item.points) ? item.points : []).filter((point) => Number.isFinite(numeric(point.x)) && Number.isFinite(numeric(point.y))),
    }))
    .filter((item) => item.points.length > 0);
  if (readable.length === 0) {
    svg.append(axisLabel("no sample", width / 2, height / 2));
    return svg;
  }
  const left = 64;
  const right = 18;
  const top = 48;
  const bottom = 50;
  const plotWidth = width - left - right;
  const plotHeight = height - top - bottom;
  let xMinimum = Infinity;
  let xMaximum = -Infinity;
  let yMaximum = 0;
  for (const item of readable) {
    for (const point of item.points) {
      xMinimum = Math.min(xMinimum, numeric(point.x));
      xMaximum = Math.max(xMaximum, numeric(point.x));
      yMaximum = Math.max(yMaximum, numeric(point.y));
    }
  }
  if (xMaximum === xMinimum) {
    xMaximum = xMinimum + 1;
  }
  const yTop = niceMaximum(yMaximum);
  for (let step = 0; step <= 4; step += 1) {
    const y = top + plotHeight - (plotHeight * step) / 4;
    gridLine(svg, left, y, left + plotWidth, y);
    svg.append(axisLabel(compactNumber((yTop * step) / 4), left - 6, y + 4, "end"));
  }
  const xPosition = (value) => left + ((value - xMinimum) / (xMaximum - xMinimum)) * plotWidth;
  const yPosition = (value) => top + plotHeight - (Math.min(yTop, Math.max(0, value)) / yTop) * plotHeight;
  for (const item of readable) {
    const path = item.points
      .map((point, index) => (index === 0 ? "M" : "L") + xPosition(numeric(point.x)).toFixed(1) + " " + yPosition(numeric(point.y)).toFixed(1))
      .join(" ");
    svg.append(svgElement("path", { d: path, fill: "none", stroke: item.color, "stroke-width": 2, "stroke-linejoin": "round" }));
    for (const point of item.points) {
      const dot = svgElement("circle", { cx: xPosition(numeric(point.x)), cy: yPosition(numeric(point.y)), r: 2, fill: item.color });
      const title = svgElement("title", {});
      title.textContent = item.label + " · battle " + numeric(point.x) + ": " + numeric(point.y) + " ms";
      dot.append(title);
      svg.append(dot);
    }
  }
  const maximumTicks = Math.max(2, Math.floor(plotWidth / 75));
  const span = xMaximum - xMinimum;
  const tickStep = Math.max(1, Math.ceil(span / maximumTicks));
  const ticks = [];
  for (let value = xMinimum; value <= xMaximum; value += tickStep) {
    ticks.push(value);
  }
  if (ticks[ticks.length - 1] !== xMaximum) {
    if (xMaximum - ticks[ticks.length - 1] < tickStep * 0.6) {
      ticks.pop();
    }
    ticks.push(xMaximum);
  }
  for (const value of ticks) {
    const anchor = value === xMinimum ? "start" : value === xMaximum ? "end" : "middle";
    svg.append(axisLabel(String(value), xPosition(value), top + plotHeight + 16, anchor));
  }
  svg.append(axisLabel(settings.xTitle || "Battle number", left + plotWidth / 2, height - 6, "middle"));
  const yTitle = svgElement("text", {
    x: 16, y: top + plotHeight / 2, "text-anchor": "middle", "font-size": "11", fill: "currentColor",
    opacity: "0.8", transform: "rotate(-90 16 " + (top + plotHeight / 2) + ")",
  });
  yTitle.textContent = settings.yTitle || "Milliseconds";
  svg.append(yTitle);
  legend(svg, readable, left, 16, plotWidth);
  return svg;
}

// horizontalBarChart puts category names on the y axis, so long mode names
// never collide, and draws one bar per series on a shared millisecond axis.
export function horizontalBarChart(rows, series, options) {
  const settings = options || {};
  const data = Array.isArray(rows) ? rows : [];
  const names = (Array.isArray(series) ? series : []).map((item, index) => ({
    label: item.label || "Series " + (index + 1),
    color: item.color || seriesColors[index % seriesColors.length],
  }));
  const width = settings.width || 1000;
  const labelWidth = settings.labelWidth || 160;
  const right = 24;
  const top = 32;
  const bottom = 46;
  const rowHeight = 30;
  const height = top + data.length * rowHeight + bottom;
  const svg = chartFrame(settings.label || "Horizontal bar chart", width, height);
  if (data.length === 0 || names.length === 0) {
    svg.append(axisLabel("no sample", width / 2, Math.max(40, height / 2)));
    return svg;
  }
  const plotWidth = width - labelWidth - right;
  let maximum = 0;
  for (const row of data) {
    for (const value of row.values || []) {
      maximum = Math.max(maximum, numeric(value));
    }
  }
  maximum = niceMaximum(maximum);
  for (let step = 0; step <= 4; step += 1) {
    const x = labelWidth + (plotWidth * step) / 4;
    gridLine(svg, x, top, x, top + data.length * rowHeight);
    svg.append(axisLabel(compactNumber((maximum * step) / 4), x, top + data.length * rowHeight + 16));
  }
  const barHeight = 10;
  const barGap = 2;
  data.forEach((row, index) => {
    const rowTop = top + index * rowHeight;
    svg.append(axisLabel(row.label, labelWidth - 8, rowTop + rowHeight / 2 + 4, "end"));
    const values = row.values || [];
    const groupHeight = values.length * barHeight + Math.max(0, values.length - 1) * barGap;
    const firstBarTop = rowTop + (rowHeight - groupHeight) / 2;
    values.forEach((value, seriesIndex) => {
      const numericValue = Math.max(0, numeric(value));
      const barWidth = Math.max(1, (numericValue / maximum) * plotWidth);
      const bar = svgElement("rect", {
        x: labelWidth, y: firstBarTop + seriesIndex * (barHeight + barGap), width: barWidth, height: barHeight,
        rx: 2, fill: names[seriesIndex].color,
      });
      const title = svgElement("title", {});
      title.textContent = row.label + " " + names[seriesIndex].label + ": " + numericValue + " ms";
      bar.append(title);
      svg.append(bar);
    });
  });
  svg.append(axisLabel("Milliseconds", labelWidth + plotWidth / 2, height - 6));
  legend(svg, names, labelWidth, 16, plotWidth);
  return svg;
}
