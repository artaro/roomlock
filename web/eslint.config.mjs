import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";
import eslintConfigPrettier from "eslint-config-prettier";
import checkFile from "eslint-plugin-check-file";
import simpleImportSort from "eslint-plugin-simple-import-sort";
import sonarjs from "eslint-plugin-sonarjs";
import tseslint from "typescript-eslint";

export default tseslint.config(
  // 1. Next.js rules
  ...nextVitals,
  ...nextTs,

  // 2. Clean Code rules
  sonarjs.configs.recommended,

  {
    plugins: {
      "simple-import-sort": simpleImportSort,
      "check-file": checkFile,
    },
    rules: {
      // --- No Namespace Import only 'react' ---
      "no-restricted-syntax": [
        "error",
        {
          selector:
            "ImportDeclaration[source.value='react'] > ImportNamespaceSpecifier",
          message:
            "Don't use a namespace import for 'react'. Use named imports instead, e.g. import { useState, useEffect } from 'react'.",
        },
      ],

      // --- Clean Code ---
      "sonarjs/cognitive-complexity": ["warn", 15],
      "max-lines-per-function": [
        "warn",
        { max: 120, skipBlankLines: true, skipComments: true },
      ],
      "@typescript-eslint/no-explicit-any": "error",
      "@typescript-eslint/consistent-type-imports": [
        "warn",
        { prefer: "type-imports", fixStyle: "inline-type-imports" },
      ],
      "@typescript-eslint/no-unused-vars": [
        "warn",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],

      // --- Structure ---
      "simple-import-sort/imports": "error",
      "simple-import-sort/exports": "error",
      "check-file/folder-naming-convention": [
        "error",
        { "src/**/": "NEXT_JS_APP_ROUTER_CASE" }, // kebab-case, plus [id] and (group)
      ],

      // --- Reduce DRY ---
      "sonarjs/no-duplicate-string": ["warn", { threshold: 3 }],
    },
  },
  {
    // Tests talk to local servers (the fake API, Next on localhost) over http.
    files: ["e2e/**", "src/test/**"],
    rules: { "sonarjs/no-clear-text-protocols": "off" },
  },
  {
    // Only helpers.ts's `test` fails when a page breaks its policy (spec 017 R19).
    files: ["e2e/*.spec.ts"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          name: "@playwright/test",
          importNames: ["test"],
          message: "Import test from ./helpers.",
        },
      ],
    },
  },
  {
    ignores: [
      ".next/**",
      "node_modules/**",
      "out/**",
      "build/**",
      "next-env.d.ts",
      "src/lib/api/schema.ts", // generated (spec 006 R1)
    ],
  },
  eslintConfigPrettier
);
