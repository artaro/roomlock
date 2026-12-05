import { dirname } from "path";
import { fileURLToPath } from "url";

import { FlatCompat } from "@eslint/eslintrc";
import eslintConfigPrettier from "eslint-config-prettier";
import checkFile from "eslint-plugin-check-file";
import simpleImportSort from "eslint-plugin-simple-import-sort";
import sonarjs from "eslint-plugin-sonarjs";
import tseslint from "typescript-eslint";

const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);

const compat = new FlatCompat({ baseDirectory: __dirname });

export default tseslint.config(
  // 1. Next.js rules
  ...compat.extends("next/core-web-vitals", "next/typescript"),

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
            "ห้ามใช้ Namespace Import กับ 'react' กรุณาใช้ Named Import แทน เช่น import { useState, useEffect } from 'react'",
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
        { "src/**/": "KEBAB_CASE" },
      ],

      // --- Reduce DRY ---
      "sonarjs/no-duplicate-string": ["warn", { threshold: 3 }],
    },
  },
  {
    ignores: [".next/**", "node_modules/**", "out/**", "build/**"],
  },
  eslintConfigPrettier
);
