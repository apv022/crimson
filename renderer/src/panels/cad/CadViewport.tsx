import { useEffect, useRef, useState } from "react";
import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import type { CadPart } from "./model";
import { cadPartTriangles } from "./geometry";
import styles from "./CadModelerPanel.module.css";

const MAX_PIXEL_RATIO = 1.5;

function geometryKey(part: CadPart): string {
  return JSON.stringify([part.kind, part.dimensions, part.position, part.rotation]);
}

function disposeMesh(mesh: THREE.Mesh) {
  mesh.geometry.dispose();
  const materials = Array.isArray(mesh.material) ? mesh.material : [mesh.material];
  materials.forEach(material => material.dispose());
}

export function CadViewport({ parts, selectedId, onSelect }: { parts: CadPart[]; selectedId: string | null; onSelect: (id: string | null) => void }) {
  const hostRef = useRef<HTMLDivElement>(null);
  const sceneRef = useRef<THREE.Scene | null>(null);
  const groupRef = useRef<THREE.Group | null>(null);
  const requestRenderRef = useRef<(() => void) | null>(null);
  const callbacksRef = useRef({ onSelect, selectedId });
  const [unavailable, setUnavailable] = useState("");
  const [viewportReady, setViewportReady] = useState(0);
  callbacksRef.current = { onSelect, selectedId };

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;

    let renderer: THREE.WebGLRenderer | undefined;
    let scene: THREE.Scene | undefined;
    let group: THREE.Group | undefined;
    let camera: THREE.PerspectiveCamera | undefined;
    let controls: OrbitControls | undefined;
    let pick: ((event: PointerEvent) => void) | undefined;
    let frame = 0;
    let disposed = false;
    let initializationFailed = false;
    let lastWidth = 0;
    let lastHeight = 0;

    const render = () => {
      frame = 0;
      if (disposed || !renderer || !scene || !camera || !controls || host.clientWidth <= 0 || host.clientHeight <= 0) return;
      controls.update();
      renderer.render(scene, camera);
    };

    const requestRender = () => {
      if (disposed || frame || !renderer || host.clientWidth <= 0 || host.clientHeight <= 0) return;
      frame = requestAnimationFrame(render);
    };

    const resize = () => {
      const width = host.clientWidth;
      const height = host.clientHeight;
      // FlexLayout mounts inactive tab content with display:none. Do not allocate
      // a WebGL context until the CAD tab has a real, visible layout size.
      if (width <= 0 || height <= 0) {
        lastWidth = 0;
        lastHeight = 0;
        return;
      }
      if (initializationFailed) return;
      if (!renderer) {
        try {
          renderer = new THREE.WebGLRenderer({
            antialias: false,
            alpha: false,
            powerPreference: "low-power",
          });
          renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, MAX_PIXEL_RATIO));
          renderer.setClearColor("#131720");
          host.appendChild(renderer.domElement);

          scene = new THREE.Scene();
          scene.background = new THREE.Color("#131720");
          scene.add(new THREE.HemisphereLight(0xdbe8ff, 0x343746, 2.1));
          const key = new THREE.DirectionalLight(0xffffff, 2.5);
          key.position.set(-90, 130, 110);
          scene.add(key);
          scene.add(new THREE.GridHelper(500, 50, 0x536073, 0x303744));
          scene.add(new THREE.AxesHelper(25));
          group = new THREE.Group();
          scene.add(group);
          sceneRef.current = scene;
          groupRef.current = group;

          camera = new THREE.PerspectiveCamera(42, 1, 0.1, 100_000);
          camera.position.set(125, 115, 150);
          controls = new OrbitControls(camera, renderer.domElement);
          controls.target.set(0, 0, 0);
          controls.enableDamping = true;
          controls.dampingFactor = 0.08;
          controls.minDistance = 2;
          controls.maxDistance = 10_000;
          controls.addEventListener("change", requestRender);
          requestRenderRef.current = requestRender;

          const raycaster = new THREE.Raycaster();
          const pointer = new THREE.Vector2();
          pick = (event: PointerEvent) => {
            if (event.button !== 0 || !group || !camera) return;
            const rect = renderer?.domElement.getBoundingClientRect();
            if (!rect || rect.width <= 0 || rect.height <= 0) return;
            pointer.set(((event.clientX - rect.left) / rect.width) * 2 - 1, -((event.clientY - rect.top) / rect.height) * 2 + 1);
            raycaster.setFromCamera(pointer, camera);
            const hit = raycaster.intersectObjects(group.children, false)[0];
            callbacksRef.current.onSelect(hit ? String(hit.object.userData.partId) : null);
          };
          renderer.domElement.addEventListener("pointerdown", pick);

          lastWidth = 0;
          lastHeight = 0;
          setUnavailable("");
          setViewportReady(ready => ready + 1);
        } catch (error) {
          initializationFailed = true;
          controls?.dispose();
          if (pick) renderer?.domElement.removeEventListener("pointerdown", pick);
          scene?.traverse(object => {
            if (object instanceof THREE.Mesh || object instanceof THREE.Line) {
              object.geometry.dispose();
              const materials = Array.isArray(object.material) ? object.material : [object.material];
              materials.forEach(material => material.dispose());
            }
          });
          renderer?.dispose();
          renderer?.forceContextLoss();
          renderer?.domElement.remove();
          renderer = undefined;
          scene = undefined;
          group = undefined;
          camera = undefined;
          controls = undefined;
          sceneRef.current = null;
          groupRef.current = null;
          requestRenderRef.current = null;
          if (!disposed) setUnavailable(`WebGL viewport unavailable: ${error instanceof Error ? error.message : String(error)}`);
          return;
        }
      }

      if (width === lastWidth && height === lastHeight) return;
      lastWidth = width;
      lastHeight = height;
      renderer.setSize(width, height, false);
      if (camera) {
        camera.aspect = width / height;
        camera.updateProjectionMatrix();
      }
      requestRender();
    };

    const observer = new ResizeObserver(resize);
    observer.observe(host);
    resize();

    return () => {
      disposed = true;
      cancelAnimationFrame(frame);
      observer.disconnect();
      requestRenderRef.current = null;
      controls?.removeEventListener("change", requestRender);
      controls?.dispose();
      if (pick) renderer?.domElement.removeEventListener("pointerdown", pick);
      scene?.traverse(object => {
        if (object instanceof THREE.Mesh || object instanceof THREE.Line) {
          object.geometry.dispose();
          const materials = Array.isArray(object.material) ? object.material : [object.material];
          materials.forEach(material => material.dispose());
        }
      });
      renderer?.dispose();
      renderer?.forceContextLoss();
      renderer?.domElement.remove();
      sceneRef.current = null;
      groupRef.current = null;
    };
  }, []);

  useEffect(() => {
    const group = groupRef.current;
    if (!group) return;

    const existing = new Map<string, THREE.Mesh>();
    for (const child of group.children) {
      if (child instanceof THREE.Mesh) existing.set(String(child.userData.partId), child);
    }

    for (const part of parts) {
      const key = geometryKey(part);
      const previous = existing.get(part.id);
      if (previous?.userData.geometryKey === key) {
        existing.delete(part.id);
        continue;
      }
      if (previous) {
        group.remove(previous);
        disposeMesh(previous);
        existing.delete(part.id);
      }

      const triangles = cadPartTriangles(part, true);
      const positions = triangles.flatMap(triangle => triangle);
      const geometry = new THREE.BufferGeometry();
      geometry.setAttribute("position", new THREE.Float32BufferAttribute(positions, 3));
      geometry.computeVertexNormals();
      const material = new THREE.MeshStandardMaterial({ color: part.id === selectedId ? 0x49d5bd : 0x8394ad, roughness: 0.54, metalness: 0.18 });
      const mesh = new THREE.Mesh(geometry, material);
      mesh.userData.partId = part.id;
      mesh.userData.geometryKey = key;
      group.add(mesh);
    }

    for (const mesh of existing.values()) {
      group.remove(mesh);
      disposeMesh(mesh);
    }
    requestRenderRef.current?.();
  }, [parts, viewportReady]);

  useEffect(() => {
    const group = groupRef.current;
    if (!group) return;
    for (const child of group.children) {
      if (!(child instanceof THREE.Mesh)) continue;
      const materials = Array.isArray(child.material) ? child.material : [child.material];
      const color = child.userData.partId === selectedId ? 0x49d5bd : 0x8394ad;
      materials.forEach(material => (material as THREE.MeshStandardMaterial).color.setHex(color));
    }
    requestRenderRef.current?.();
  }, [selectedId, viewportReady]);

  return <div className={styles.viewportFrame}>
    <div ref={hostRef} className={styles.viewportCanvas} aria-label="3D CAD viewport" />
    <div className={styles.viewportLabels}><span>X</span><span>Y</span><span>Z · UP</span></div>
    <div className={styles.viewportHelp}>Left-drag orbit · right-drag pan · wheel zoom · click a solid to select</div>
    {unavailable && <div className={styles.viewportError} role="alert">{unavailable}</div>}
    {!unavailable && parts.length === 0 && <div className={styles.viewportEmpty}>Add a box or cylinder to start a model.</div>}
  </div>;
}
