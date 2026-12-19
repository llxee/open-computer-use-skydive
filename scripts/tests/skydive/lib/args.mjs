// Minimal argv parser: --flag (boolean), --key value, --key=value, repeated flags -> array.
export function parseArgs(argv = process.argv.slice(2)) {
  const out = { _: [] };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--') {
      out._.push(...argv.slice(i + 1));
      break;
    }
    if (arg.startsWith('--')) {
      const eq = arg.indexOf('=');
      let key;
      let value;
      if (eq > 0) {
        key = arg.slice(2, eq);
        value = arg.slice(eq + 1);
      } else {
        key = arg.slice(2);
        if (argv[i + 1] !== undefined && !argv[i + 1].startsWith('--')) {
          value = argv[i + 1];
          i += 1;
        } else {
          value = true;
        }
      }
      const camel = key.replace(/-([a-z0-9])/g, (_match, char) => char.toUpperCase());
      if (Object.prototype.hasOwnProperty.call(out, camel)) {
        out[camel] = Array.isArray(out[camel]) ? [...out[camel], value] : [out[camel], value];
      } else {
        out[camel] = value;
      }
    } else {
      out._.push(arg);
    }
  }
  return out;
}

export function asList(value) {
  if (value === undefined || value === null) return [];
  return Array.isArray(value) ? value : [value];
}

export function numberArg(value, fallback) {
  if (value === undefined || value === true || value === null || value === '') return fallback;
  const parsed = Number(value);
  if (!Number.isFinite(parsed)) {
    throw new Error(`Expected a number, got: ${value}`);
  }
  return parsed;
}
