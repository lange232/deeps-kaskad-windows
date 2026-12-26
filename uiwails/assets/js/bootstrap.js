const editorQuery = new URLSearchParams(location.search);
const isTunnelEditorWindow = editorQuery.has('edit');
if (isTunnelEditorWindow) {
  document.documentElement.classList.add('tunnel-editor-page');
  document.documentElement.lang = editorQuery.get('language') === 'ru' ? 'ru' : 'en';
}
