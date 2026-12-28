// The drawings of the machines, by kind. They're side-on and in greys, like a
// control room screen, so that only a problem has a strong colour. style.css
// sets the greys, and moves the parts with a class while a job runs.

const DRAWINGS = {
  // A spiral mixer, with the front of its bowl cut away to show the dough. The
  // spiral is longer than the bowl and slides down behind a clip, which looks
  // like it's turning.
  mixer: `<svg viewBox="0 0 160 124" aria-hidden="true">
    <defs><clipPath id="spiral-clip"><path d="M108 38h28v58h-28z"/></clipPath></defs>
    <path d="M18 116h12v5H18zM122 116h12v5h-12z" fill="var(--iron)"/>
    <path d="M10 108q0-4 4-4h126q6 0 6 6v6H10z" fill="var(--steel-dark)"/>
    <path d="M10 18q0-10 10-10h108q14 0 14 14v14H46v68H10z" fill="var(--steel)"/>
    <path d="M10 18q0-10 10-10h108q9 0 12.5 6H22q-5 0-5 5v85h-7z" fill="var(--steel-light)"/>
    <path d="M46 36h96v4H46z" fill="var(--steel-dark)"/>
    <rect x="54" y="16" width="34" height="13" rx="2" fill="var(--iron)"/>
    <path d="M58 22.5h12" stroke="var(--steel-light)" stroke-width="2.5"/>
    <circle cx="76" cy="22.5" r="2.3" fill="var(--steel-light)"/>
    <circle cx="83" cy="22.5" r="2.3" fill="var(--steel-dark)"/>
    <path d="M22 56h14M22 62h14M22 68h14M22 74h14" stroke="var(--steel-dark)" stroke-width="2.5" stroke-linecap="round"/>
    <path d="M56 58h84v38q0 8-8 8H64q-8 0-8-8z" fill="var(--steel-light)"/>
    <path d="M61 58h74v36q0 5-5 5H66q-5 0-5-5z" fill="var(--inside)"/>
    <path d="M118 40h8v6h-8z" fill="var(--iron)"/>
    <g clip-path="url(#spiral-clip)"><path class="spiral" d="M122 14${"c14 4 14 4 0 8s-14 4 0 8".repeat(6)}"
      fill="none" stroke="var(--steel)" stroke-width="4.5" stroke-linecap="round"/></g>
    <path d="M58 57Q62 42 72 40M74 57Q76 44 84 40M90 57Q92 46 97 40M106 57V40M138 57V40"
      fill="none" stroke="var(--steel-dark)" stroke-width="1.5"/>
    <rect x="53" y="55" width="90" height="5" rx="2.5" fill="var(--steel-dark)"/>
  </svg>`,

  // A deck oven with two decks. The batch's number sits on a loaf in the top
  // one, so that deck has fewer plain loaves.
  oven: `<svg viewBox="0 0 160 124" aria-hidden="true">
    <path d="M112 0h16v8h-16zM22 112h10v9H22zM128 112h10v9h-10z" fill="var(--iron)"/>
    <rect x="12" y="14" width="136" height="99" rx="3" fill="var(--steel)"/>
    <path d="M14 6h132l8 11H6z" fill="var(--steel-dark)"/>
    <path d="M6 17h148v3H6z" fill="var(--iron)"/>
    <path d="M121 20h27v90q0 3-3 3h-24z" fill="var(--steel-light)"/>
    ${[{ y: 24, loaves: [29, 90.5] }, { y: 68, loaves: [29, 49.5, 70, 90.5] }].map(({ y, loaves }) => `
    <rect x="18" y="${y}" width="98" height="41" rx="3" fill="var(--steel-light)"/>
    <rect class="glass" x="23" y="${y + 3}" width="88" height="30" rx="2"/>
    <path d="M23 ${y + 31}h88" stroke="var(--steel-dark)" stroke-width="2"/>
    <g class="loaves">${loaves.map((x) => `<path d="M${x} ${y + 30}v-7q0-7 7.5-7t7.5 7v7z"/>`).join("")}</g>
    <path d="M30 ${y + 37}h74" stroke="var(--iron)" stroke-width="3" stroke-linecap="round"/>
    <rect x="126" y="${y + 3}" width="17" height="8" rx="1.5" fill="var(--iron)"/>
    <circle cx="134.5" cy="${y + 24}" r="6" fill="var(--steel-dark)"/>
    <path d="M134.5 ${y + 24}v-5" stroke="var(--inside)" stroke-width="2" stroke-linecap="round"/>`).join("")}
  </svg>`,
};
