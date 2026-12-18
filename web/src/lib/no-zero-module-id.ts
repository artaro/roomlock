// Works around a Next.js 15.5 bug that made CI flaky ("Could not find the
// module ... in the React Client Manifest").
//
// Next's client manifest plugin finds a client component that webpack merged
// into a concatenated module through that module's id, and checks the id with
// `if (concatenatedModId)`. Webpack ids are numbers, so a module whose id is 0
// is left out of the manifest, and every page that renders it fails with a 500.
// Next 16 checks `!== null` instead; 15.5.31, the latest 15.5 release, still
// has the bug.
//
// The ids are not stable: Server Action ids get a new random salt every
// build, and the concatenated modules around them change id with them, even
// for the same commit. Both components that failed in CI (checkout-forms.tsx
// and sign-out-button.tsx) import a Server Action, so now and then one of them
// drew id 0 and only that build failed.
//
// Remove this file once Next is on 16 or later.

const NAME = "NoZeroModuleId";

type ModuleId = string | number | null;

/** The parts of webpack's ChunkGraph this plugin uses. */
export type ChunkGraphLike<M> = {
  getModuleId(module: M): ModuleId;
  setModuleId(module: M, id: string | number): void;
};

type CompilerLike = {
  hooks: {
    compilation: {
      tap(
        name: string,
        fn: (compilation: {
          modules: Iterable<unknown>;
          chunkGraph: ChunkGraphLike<unknown>;
          hooks: {
            moduleIds: {
              tap(
                options: { name: string; stage: number },
                fn: () => void
              ): void;
            };
          };
        }) => void
      ): void;
    };
  };
};

/**
 * Gives the module with id 0, if there is one, the smallest unused positive
 * id. Returns that module, or undefined when no module had id 0.
 */
export function moveOffZero<M>(
  modules: Iterable<M>,
  chunkGraph: ChunkGraphLike<M>
): M | undefined {
  const used = new Set<ModuleId>();
  let zero: M | undefined;
  for (const m of modules) {
    const id = chunkGraph.getModuleId(m);
    if (id === 0) zero = m;
    used.add(id);
  }
  if (zero === undefined) return undefined;
  let id = 1;
  while (used.has(id) || used.has(String(id))) id++;
  chunkGraph.setModuleId(zero, id);
  return zero;
}

/** Webpack plugin: no module keeps id 0 in the compilation it is added to. */
export class NoZeroModuleId {
  apply(compiler: CompilerLike) {
    compiler.hooks.compilation.tap(NAME, (compilation) => {
      // Stage 100: after webpack's own id plugins (stage 0) have run.
      compilation.hooks.moduleIds.tap({ name: NAME, stage: 100 }, () => {
        moveOffZero(compilation.modules, compilation.chunkGraph);
      });
    });
  }
}
