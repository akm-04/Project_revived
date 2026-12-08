"use strict";

// Inline SVG charts for the client bench: no library, no CDN, no network. The
// page passes plain rows and gets one accessible <svg> back.

const namespace = "http://www.w3.org/2000/svg";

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

function extent(rows) {
  let maximum = 0;
  for (const row of rows) {
    maximum = Math.max(maximum, Number(row.value) || 0);
  }
  return maximum;
}

// barChart draws one bar per row with its label underneath and its value above.
export function barChart(rows, options) {
  const settings = options || {};
  const data = Array.isArray(rows) ? rows : [];
  const width = settings.width || 480;
  const height = settings.height || 160;
  const svg = chartFrame(settings.label || "Bar chart", width, height);
  if (data.length === 0) {
    return svg;
  }
  const maximum = extent(data) || 1;
  const slot = width / data.length;
  const barWidth = Math.max(4, slot * 0.6);
  data.forEach((row, index) => {
    const value = Math.max(0, Number(row.value) || 0);
    const barHeight = Math.round((value / maximum) * (height - 44));
    const x = index * slot + (slot - barWidth) / 2;
    const y = height - 24 - barHeight;
    const bar = svgElement("rect", { x: x, y: y, width: barWidth, height: Math.max(1, barHeight), rx: 3, fill: settings.color || "#206bc4" });
    const title = svgElement("title", {});
    title.textContent = row.label + ": " + row.value;
    bar.append(title);
    svg.append(bar);
    const caption = svgElement("text", { x: index * slot + slot / 2, y: height - 8, "text-anchor": "middle", "font-size": "10", fill: "currentColor", opacity: "0.75" });
    caption.textContent = row.label;
    svg.append(caption);
    if (value > 0) {
      const number = svgElement("text", { x: index * slot + slot / 2, y: Math.max(10, y - 4), "text-anchor": "middle", "font-size": "10", fill: "currentColor" });
      number.textContent = String(row.value);
      svg.append(number);
    }
  });
  return svg;
}

// lineChart draws one point per row and connects them in read order.
export function lineChart(rows, options) {
  const settings = options || {};
  const data = Array.isArray(rows) ? rows : [];
  const width = settings.width || 480;
  const height = settings.height || 160;
  const svg = chartFrame(settings.label || "Line chart", width, height);
  if (data.length === 0) {
    return svg;
  }
  const maximum = extent(data) || 1;
  const step = data.length === 1 ? 0 : (width - 24) / (data.length - 1);
  const points = data.map((row, index) => {
    const value = Math.max(0, Number(row.value) || 0);
    return {
      x: 12 + index * step,
      y: height - 24 - Math.round((value / maximum) * (height - 44)),
      row: row,
    };
  });
  const path = points.map((point, index) => (index === 0 ? "M" : "L") + point.x + " " + point.y).join(" ");
  svg.append(svgElement("path", { d: path, fill: "none", stroke: settings.color || "#206bc4", "stroke-width": 2 }));
  for (const point of points) {
    const dot = svgElement("circle", { cx: point.x, cy: point.y, r: 3, fill: settings.color || "#206bc4" });
    const title = svgElement("title", {});
    title.textContent = point.row.label + ": " + point.row.value;
    dot.append(title);
    svg.append(dot);
  }
  const last = points[points.length - 1];
  const caption = svgElement("text", { x: last.x, y: height - 8, "text-anchor": "end", "font-size": "10", fill: "currentColor", opacity: "0.75" });
  caption.textContent = data[data.length - 1].label;
  svg.append(caption);
  return svg;
}
// groupedBarChart draws two or more values per label, each series one colour.
export function groupedBarChart(groups, series, options) {
  const settings = options || {};
  const data = Array.isArray(groups) ? groups : [];
  const names = Array.isArray(series) ? series : [];
  const width = settings.width || 480;
  const height = settings.height || 160;
  const svg = chartFrame(settings.label || "Grouped bar chart", width, height);
  if (data.length === 0 || names.length === 0) {
    return svg;
  }
  let maximum = 0;
  for (const group of data) {
    for (const value of group.values || []) {
      maximum = Math.max(maximum, Number(value) || 0);
    }
  }
  maximum = maximum || 1;
  const slot = width / data.length;
  const barWidth = Math.max(3, (slot * 0.7) / names.length);
  const colors = settings.colors || ["#206bc4", "#f59f00", "#d63939", "#2fb344"];
  data.forEach((group, groupIndex) => {
    (group.values || []).forEach((value, seriesIndex) => {
      const numeric = Math.max(0, Number(value) || 0);
      const barHeight = Math.round((numeric / maximum) * (height - 44));
      const x = groupIndex * slot + (slot - barWidth * names.length) / 2 + seriesIndex * barWidth;
      const y = height - 24 - barHeight;
      const bar = svgElement("rect", { x: x, y: y, width: Math.max(2, barWidth - 1), height: Math.max(1, barHeight), fill: colors[seriesIndex % colors.length] });
      const title = svgElement("title", {});
      title.textContent = group.label + " " + names[seriesIndex] + ": " + value;
      bar.append(title);
      svg.append(bar);
    });
    const caption = svgElement("text", { x: groupIndex * slot + slot / 2, y: height - 8, "text-anchor": "middle", "font-size": "10", fill: "currentColor", opacity: "0.75" });
    caption.textContent = group.label;
    svg.append(caption);
  });
  return svg;
}

// histogram buckets numeric values and draws their counts.
export function histogram(values, bucketCount, options) {
  const settings = options || {};
  const data = (Array.isArray(values) ? values : []).map((value) => Math.max(0, Number(value) || 0));
  const buckets = Math.max(1, Number(bucketCount) || 8);
  if (data.length === 0) {
    return barChart([], settings);
  }
  const maximum = Math.max(...data);
  const width = Math.max(1, maximum / buckets);
  const counts = new Array(buckets).fill(0);
  for (const value of data) {
    counts[Math.min(buckets - 1, Math.floor(value / width))] += 1;
  }
  const rows = counts.map((count, index) => ({
    label: Math.round(index * width) + "+",
    value: count,
  }));
  return barChart(rows, settings);
}

// timelineBars draws one horizontal bar per row, positioned by start and end on
// a shared millisecond axis.
export function timelineBars(rows, options) {
  const settings = options || {};
  const data = Array.isArray(rows) ? rows : [];
  const width = settings.width || 480;
  const rowHeight = 22;
  const height = Math.max(40, data.length * rowHeight + 20);
  const svg = chartFrame(settings.label || "Timeline", width, height);
  if (data.length === 0) {
    return svg;
  }
  let maximum = 0;
  for (const row of data) {
    maximum = Math.max(maximum, Number(row.end) || 0);
  }
  maximum = maximum || 1;
  const labelWidth = 64;
  const axisWidth = width - labelWidth - 8;
  data.forEach((row, index) => {
    const start = Math.max(0, Number(row.start) || 0);
    const end = Math.max(start, Number(row.end) || 0);
    const x = labelWidth + (start / maximum) * axisWidth;
    const barWidth = Math.max(2, ((end - start) / maximum) * axisWidth);
    const y = 10 + index * rowHeight;
    const caption = svgElement("text", { x: 0, y: y + 10, "font-size": "10", fill: "currentColor", opacity: "0.75" });
    caption.textContent = row.label;
    svg.append(caption);
    const bar = svgElement("rect", { x: x, y: y, width: barWidth, height: 14, rx: 2, fill: settings.color || "#206bc4" });
    const title = svgElement("title", {});
    title.textContent = row.label + ": " + start + "–" + end + " ms";
    bar.append(title);
    svg.append(bar);
  });
  return svg;
}