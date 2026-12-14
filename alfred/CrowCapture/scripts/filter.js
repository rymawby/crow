ObjC.import('Foundation');

function env(name, fallback) {
  var value = $.NSProcessInfo.processInfo.environment.objectForKey(name);
  if (value.isNil()) return fallback;
  var text = ObjC.unwrap(value);
  return text && text.length ? text : fallback;
}

function uuid() {
  return ObjC.unwrap($.NSUUID.UUID.UUIDString).toLowerCase();
}

function cleanTitle(text) {
  var first = (text || '').split(/\r?\n/).filter(function (line) {
    return line.trim().length > 0;
  })[0] || '';
  first = first.replace(/^#{1,6}\s+/, '').replace(/^[-*+]\s+(\[[ xX]\]\s+)?/, '').trim();
  if (first.length > 80) first = first.substring(0, 77).trim() + '…';
  return first || 'Captured text';
}

function hostOf(url) {
  try { return $.NSURL.URLWithString(url).host ? ObjC.unwrap($.NSURL.URLWithString(url).host) : url; }
  catch (error) { return url; }
}

function main(query) {
  var trimmed = (query || '').trim();
  var origin = env('CROW_CAPTURE_ORIGIN', 'Alfred');
  var requestId = uuid();
  var items = [];

  if (!trimmed) {
    items.push({
      uid: 'crow-help',
      title: 'Type a title after “crow …”',
      subtitle: 'Or select text, a URL, or files anywhere and use Universal Actions → Capture in Crow.',
      valid: false,
      icon: { path: 'icon.png' }
    });
    items.push({
      uid: 'crow-help-ua',
      title: 'Capture selected material',
      subtitle: 'Universal Actions and File Actions preserve text, URLs, images and other files.',
      valid: false,
      icon: { path: 'icon.png' }
    });
    items.push({
      uid: 'crow-help-linkage',
      title: 'Paste a linkage:// reference as the query',
      subtitle: 'The first result captures it as a Linkage reference.',
      valid: false,
      icon: { path: 'icon.png' }
    });
    return items;
  }

  if (/^linkage:\/\//i.test(trimmed)) {
    items.push({
      uid: 'crow-linkage',
      title: 'Capture Linkage reference',
      subtitle: 'Origin ' + origin + ' · requestId ' + requestId,
      arg: JSON.stringify({ action: 'crow.keyword', kind: 'linkage', link: trimmed, origin: origin, requestId: requestId }),
      valid: true,
      icon: { path: 'icon.png' }
    });
    items.push({
      uid: 'crow-linkage-title',
      title: 'Capture the Linkage text as a title instead',
      subtitle: 'The reference is kept as the card link.',
      arg: JSON.stringify({ action: 'crow.keyword', kind: 'title', title: trimmed, origin: origin, requestId: requestId }),
      valid: true,
      icon: { path: 'icon.png' }
    });
    return items;
  }

  if (/^https?:\/\/\S+$/i.test(trimmed)) {
    items.push({
      uid: 'crow-url',
      title: 'Capture URL · ' + hostOf(trimmed),
      subtitle: 'Preserves the actual URL · origin ' + origin,
      arg: JSON.stringify({ action: 'crow.keyword', kind: 'url', url: trimmed, title: hostOf(trimmed), origin: origin, requestId: requestId }),
      valid: true,
      icon: { path: 'icon.png' }
    });
    items.push({
      uid: 'crow-url-title',
      title: 'Capture the URL as a title',
      subtitle: 'Stores the text literally instead of a web origin.',
      arg: JSON.stringify({ action: 'crow.keyword', kind: 'title', title: trimmed, origin: origin, requestId: requestId }),
      valid: true,
      icon: { path: 'icon.png' }
    });
    return items;
  }

  var title = cleanTitle(trimmed);
  items.push({
    uid: 'crow-title',
    title: 'Capture “' + title + '”',
    subtitle: 'Inbox · origin ' + origin + ' · requestId ' + requestId,
    arg: JSON.stringify({ action: 'crow.keyword', kind: 'title', title: trimmed, origin: origin, requestId: requestId }),
    valid: true,
    icon: { path: 'icon.png' }
  });
  items.push({
    uid: 'crow-title-note',
    title: 'Capture as new Markdown note',
    subtitle: 'Creates one empty note in Crow’s capture folder.',
    arg: JSON.stringify({ action: 'crow.keyword', kind: 'title', title: trimmed, newMarkdown: true, origin: origin, requestId: requestId }),
    valid: true,
    icon: { path: 'icon.png' }
  });
  return items;
}

function run(argv) {
  var items;
  try {
    items = main(argv.length ? argv[0] : '');
  } catch (error) {
    items = [{
      uid: 'crow-filter-error',
      title: 'Crow Capture could not prepare this request',
      subtitle: String(error),
      valid: false
    }];
  }
  return JSON.stringify({ skipknowledge: true, items: items });
}
