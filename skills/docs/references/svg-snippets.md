# SVG snippets

Standard pieces of a hand-written SVG diagram. The colors, the font and the sizes are the kit
defaults (`templates/docs/diagrams.md` of the kit); use the values of the project's diagram
conventions instead when they differ. Check a new file with
`python3 <this skill's folder>/scripts/check_svg.py --png <scratch> <file>`.
Replace `xx` with the file's own id prefix, a short form of the file name (`lg` for a legend).

## Root, title, marker and background

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 960 480" font-family="Inter, Segoe UI, system-ui, sans-serif" font-size="14" fill="#1A1A1A" role="img" aria-label="<What the diagram shows, in one or two sentences>">
<title><Short title></title>
<defs><marker id="xx-a" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" fill="#1A1A1A"/></marker></defs>
<rect width="960" height="480" rx="16" fill="#FFFFFF"/>
<!-- groups first, then boxes, then lines, then text -->
</svg>
```

## Boxes

```svg
<g stroke="#1A1A1A" stroke-width="2" fill="#FFFFFF">
<rect x="30" y="40" width="180" height="52" rx="10"/>                  <!-- component: our code -->
<rect x="270" y="40" width="180" height="52" rx="10" fill="#FFE8A3"/>  <!-- sensitive: secret, token, personal data -->
<rect x="510" y="40" width="180" height="52" rx="10" fill="#ECEAE4"/>  <!-- platform: the OS, a library, an outside service -->
<rect x="750" y="40" width="180" height="52" rx="10" fill="#1A1A1A"/>  <!-- our server -->
</g>
<g text-anchor="middle" font-weight="700">
<text x="120" y="64">Component</text><text x="840" y="64" fill="#FFFFFF">API</text>
</g>
<g font-size="12" fill="#55534D" text-anchor="middle">
<text x="120" y="82">second line</text>
</g>
```

## Storage (cylinder)

```svg
<g stroke="#1A1A1A" stroke-width="2" fill="#F2EFE6">
<path d="M40 172v40a80 12 0 0 0 160 0v-40"/><ellipse cx="120" cy="172" rx="80" ry="12"/>
</g>
<text x="120" y="207" text-anchor="middle" font-weight="700">Database</text>
```

## Group (layer, package, host, condition frame)

```svg
<rect x="270" y="160" width="180" height="64" rx="14" fill="#F6F4EE" stroke="#C9C5BA" stroke-dasharray="5 4"/>
<text x="286" y="184" font-weight="700" fill="#55534D" font-size="15">Data layer</text>
```

## Labeled arrows

```svg
<g fill="none" stroke="#1A1A1A" stroke-width="1.6" marker-end="url(#xx-a)">
<path d="M120 356H368"/>                                <!-- call or data -->
<path d="M370 384H122" stroke-dasharray="6 4"/>         <!-- answer, later step or option -->
<path d="M700 350H760V380H702"/>                        <!-- to itself; orthogonal only -->
</g>
<g font-size="12" fill="#55534D">
<text x="244" y="348">write</text><text x="244" y="376">answer</text>
</g>
```

Label placement and arrow length: the layout rules of the diagram conventions.

## Lifeline (sequence diagram)

```svg
<g stroke="#1A1A1A" stroke-width="2" fill="#FFFFFF"><rect x="40" y="290" width="160" height="40" rx="10"/></g>
<text x="120" y="315" text-anchor="middle" font-weight="700">ViewModel</text>
<path d="M120 330V400" stroke="#1A1A1A" stroke-width="1.4" stroke-dasharray="4 4"/>
```

## State, start and end

```svg
<circle cx="510" cy="192" r="8" fill="#1A1A1A"/>                                     <!-- start -->
<rect x="560" y="170" width="90" height="44" rx="10" fill="#FFFFFF" stroke="#1A1A1A" stroke-width="2"/>
<text x="605" y="197" text-anchor="middle" font-weight="700">State</text>
<circle cx="690" cy="192" r="9" fill="#FFFFFF" stroke="#1A1A1A" stroke-width="2"/>
<circle cx="690" cy="192" r="5" fill="#1A1A1A"/>                                     <!-- end -->
```

## Table with types (data diagram)

```svg
<rect x="20" y="20" width="260" height="114" rx="10" fill="#FFE8A3" stroke="#1A1A1A" stroke-width="2"/>
<path d="M20 50H280" stroke="#1A1A1A" stroke-width="1.2"/>
<text x="32" y="40" font-weight="700" font-size="13">users</text>
<text x="32" y="68" font-size="12">id <tspan fill="#55534D" font-weight="700">PK</tspan></text>
<text x="268" y="68" font-size="11.5" text-anchor="end" fill="#55534D">uuid</text>
<text x="32" y="86" font-size="12">email <tspan fill="#55534D" font-weight="700">UQ</tspan></text>
<text x="268" y="86" font-size="11.5" text-anchor="end" fill="#55534D">text</text>
```

A relation between tables is a plain line (`stroke-width="1.4"`, no marker) from key to key.

## Highlight (impact copies only)

Only a copy made for an impact analysis uses the accent; a diagram of the docs never does.

```svg
<!-- 4 px outside the touched box, drawn last -->
<rect x="26" y="36" width="188" height="60" rx="12" fill="none" stroke="#C2255C" stroke-width="3"/>
<!-- a touched arrow and its label -->
<path d="M120 356H368" fill="none" stroke="#C2255C" stroke-width="3" marker-end="url(#xx-a)"/>
<text x="244" y="348" font-size="12" font-weight="700" fill="#C2255C">write</text>
```
