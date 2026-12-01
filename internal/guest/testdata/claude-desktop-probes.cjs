// Emit the installed macOS build's own POSIX probe/reattach commands for the
// opt-in transport test. Read only its application bundle. Module identifiers
// pin this qualification to Desktop 7.37095.0. Run from the repository root.
const fs = require("node:fs");
const vm = require("node:vm");
const crypto = require("node:crypto");
const acorn = require(require.resolve("acorn", { paths: [process.cwd() + "/ui"] }));

const bundle = fs.readFileSync("/Applications/Claude.app/Contents/Resources/app.asar");
const header = JSON.parse(bundle.toString("utf8", 16, 16 + bundle.readUInt32LE(12)));

function source(name) {
  const entry = header.files[".vite"].files.build.files[name];
  if (!entry) throw new Error("Expected Claude Desktop 7.37095.0");
  const offset = 8 + bundle.readUInt32LE(4) + Number(entry.offset);
  return bundle.toString("utf8", offset, offset + entry.size);
}

// Load only the command generators and the constants they reference. Importing
// the application entry point would initialize the developer's Desktop session.
function generators(code, environment) {
  const context = vm.createContext(environment);
  const definitions = new Map();
  const tree = acorn.parse(code, { ecmaVersion: "latest" });
  for (const statement of tree.body) {
    if (statement.type === "FunctionDeclaration") {
      definitions.set(statement.id.name, code.slice(statement.start, statement.end));
    }
    for (const declaration of statement.declarations || []) {
      if (declaration.id.type !== "Identifier" || !declaration.init) continue;
      const name = declaration.id.name;
      const value = code.slice(declaration.init.start, declaration.init.end);
      definitions.set(name, `var ${name} = (${value});`);
    }
  }
  function evaluate(expression, stack = []) {
    for (;;) {
      try {
        return vm.runInContext(expression, context, {timeout: 1500});
      } catch (error) {
        const missing = /^([\w$]+) is not defined$/.exec(error.message)?.[1];
        if (!definitions.has(missing) || stack.includes(missing)) throw error;
        evaluate(definitions.get(missing), [...stack, missing]);
      }
    }
  }
  return evaluate;
}

const layout = source("index.chunk-zlLu4KiP.js");
const readConstant = generators(layout, {});
const constants = {};
for (const key of ["hZ", "pZ", "vZ"]) {
  const name = layout.match(new RegExp(`exports\\.${key}=([\\w$]+)`))[1];
  constants[key] = readConstant(name);
}
const quoting = { exports: {}, Buffer };
vm.runInNewContext(source("index.chunk-CUsZCMk8.js"), quoting);
const options = { localVersion: "fixture-version", clientId: "fixture-computer" };
const command = generators(source("index.chunk-E_D377Yz.js"), {
  Buffer, z: crypto, t: constants, h: quoting.exports,
  fixtureHome: "/home/developer", options, nonce: crypto.randomBytes(8).toString("hex"),
});
const cases = [];
for (const treeLook of [false, true]) {
  for (const minimumProbe of [false, true]) {
    for (const cliCheck of ["none", "exists", "runs"]) {
      options.treeLook = treeLook;
      options.cliCheck = cliCheck;
      options.cliRelPathToVerify = cliCheck === "none" ? undefined : ".claude/remote/ccd-cli/fixture-cli";
      // Zw is the shipped folded-probe/bridge writer. Invoke its five
      // builders with the regular POSIX home and no managed launcher.
      const emitted = command(`Re(ze(fixtureHome)) + rS(${minimumProbe}) +
        Zx(undefined, nonce) + jx(options, undefined, false) + Xw(options, nonce, false)`);
      cases.push({ name: `tree-${treeLook}/minimal-${minimumProbe}/cli-${cliCheck}`, command: emitted });
    }
  }
}
process.stdout.write(JSON.stringify(cases));
