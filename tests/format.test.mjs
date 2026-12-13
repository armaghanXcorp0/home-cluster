import test from "node:test";
import assert from "node:assert/strict";
import { formatBytes, formatPercent } from "../apps/desktop/src/lib/format.js";

test("formatBytes handles bytes and binary boundaries", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(25), "25 B");
  assert.equal(formatBytes(1024), "1.0 KB");
  assert.equal(formatBytes(1024 ** 2), "1.0 MB");
  assert.equal(formatBytes(1024 ** 3), "1.0 GB");
  assert.equal(formatBytes(1024 ** 4), "1.0 TB");
});

test("formatBytes marks invalid readings unavailable", () => {
  assert.equal(formatBytes(-1), "Unavailable");
  assert.equal(formatBytes(Number.NaN), "Unavailable");
  assert.equal(formatBytes(Number.POSITIVE_INFINITY), "Unavailable");
});

test("formatPercent accepts only finite values in range", () => {
  assert.equal(formatPercent(0), "0.0%");
  assert.equal(formatPercent(42.25), "42.3%");
  assert.equal(formatPercent(100), "100.0%");
  assert.equal(formatPercent(-0.1), "Unavailable");
  assert.equal(formatPercent(100.1), "Unavailable");
  assert.equal(formatPercent(Number.NaN), "Unavailable");
  assert.equal(formatPercent(Number.POSITIVE_INFINITY), "Unavailable");
});
