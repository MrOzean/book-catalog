// Встроенный словарь из 512 общеупотребительных английских слов (3–8 букв)
// для генерации запоминающихся OPDS-паролей без внешних зависимостей.
// 512 слов = 9 бит энтропии на слово; 7 слов дают 63 бита.
// Исключены слова с дефисами, апострофами и неоднозначным написанием.
export const PASSPHRASE_WORDS: readonly string[] = [
  // 1–16
  'able', 'about', 'above', 'actor', 'acute', 'adapt', 'after', 'again', 'agave', 'agent',
  'agile', 'agree', 'ahead', 'aimer', 'aisle', 'alien',
  // 17–32
  'alley', 'alloy', 'alpha', 'altar', 'alter', 'amber', 'amble', 'amend', 'amid', 'amity',
  'ample', 'amuse', 'angel', 'anger', 'angle', 'angry',
  // 33–48
  'ankle', 'annex', 'annoy', 'anvil', 'apart', 'apple', 'apron', 'arbor', 'arch', 'arena',
  'argue', 'arise', 'armor', 'aroma', 'array', 'arrow',
  // 49–64
  'aside', 'askew', 'aspen', 'asset', 'atlas', 'atom', 'attic', 'audio', 'audit', 'aunt',
  'autumn', 'avail', 'avoid', 'awake', 'award', 'aware',
  // 65–80
  'awful', 'axiom', 'axis', 'azure', 'bacon', 'badge', 'bagel', 'baker', 'bald', 'bale',
  'banjo', 'bank', 'banner', 'barn', 'basil', 'basin',
  // 81–96
  'basket', 'batch', 'bath', 'baton', 'beach', 'bead', 'beak', 'beam', 'bean', 'bear',
  'beauty', 'beaver', 'beech', 'beef', 'beet', 'bell',
  // 97–112
  'belt', 'bench', 'berry', 'berth', 'bias', 'bicep', 'bike', 'bill', 'bind', 'birch',
  'bird', 'birth', 'bison', 'blade', 'blame', 'blank',
  // 113–128
  'blast', 'blaze', 'bleak', 'blend', 'bless', 'blimp', 'blind', 'blink', 'bliss', 'block',
  'blond', 'blood', 'bloom', 'blot', 'blouse', 'blow',
  // 129–144
  'blue', 'bluff', 'blunt', 'blur', 'blush', 'board', 'boast', 'boat', 'body', 'boil',
  'bold', 'bolt', 'bomb', 'bond', 'bone', 'bonus',
  // 145–160
  'book', 'boom', 'boost', 'boot', 'border', 'bore', 'borrow', 'boss', 'bottle', 'bottom',
  'bounce', 'bound', 'bounty', 'bowl', 'boxer', 'brace',
  // 161–176
  'brag', 'braid', 'brain', 'brake', 'branch', 'brand', 'brave', 'bravo', 'bread', 'break',
  'breath', 'breed', 'breeze', 'brick', 'bride', 'bridge',
  // 177–192
  'brief', 'bright', 'brim', 'brine', 'bring', 'brink', 'brisk', 'broad', 'broil', 'bronze',
  'brook', 'broom', 'broth', 'brown', 'brush', 'brute',
  // 193–208
  'bubble', 'bucket', 'buckle', 'budget', 'build', 'bulb', 'bulk', 'bull', 'bully', 'bump',
  'bunch', 'bundle', 'bunk', 'bunny', 'buoy', 'burden',
  // 209–224
  'bureau', 'burly', 'burn', 'burp', 'burst', 'bush', 'bust', 'busy', 'butler', 'buyer',
  'buzz', 'cabin', 'cable', 'cache', 'cactus', 'cadet',
  // 225–240
  'cafe', 'cage', 'cake', 'calm', 'camel', 'camera', 'camp', 'canal', 'canary', 'candle',
  'candy', 'cane', 'canine', 'canoe', 'canon', 'canyon',
  // 241–256
  'cape', 'caper', 'captain', 'carbon', 'card', 'care', 'career', 'cargo', 'carol', 'carp',
  'carpet', 'carrot', 'cart', 'carve', 'case', 'cash',
  // 257–272
  'cashew', 'cask', 'castle', 'cat', 'catch', 'cattle', 'cause', 'cave', 'cedar', 'ceiling',
  'celery', 'cell', 'cello', 'cement', 'census', 'cent',
  // 273–288
  'center', 'cereal', 'chain', 'chair', 'chalk', 'champ', 'chance', 'change', 'channel', 'chant',
  'chaos', 'chapel', 'chapter', 'char', 'charge', 'chariot',
  // 289–304
  'charity', 'charm', 'chart', 'chase', 'chasm', 'cheap', 'cheat', 'check', 'cheek', 'cheer',
  'cheese', 'chef', 'cherry', 'chess', 'chest', 'chew',
  // 305–320
  'chick', 'chief', 'child', 'chili', 'chill', 'chime', 'chimp', 'chin', 'china', 'chisel',
  'chive', 'choice', 'choir', 'choke', 'chop', 'choral',
  // 321–336
  'chord', 'chore', 'chorus', 'chow', 'chrome', 'chubby', 'chuck', 'chug', 'chum', 'chunk',
  'church', 'churn', 'chute', 'cider', 'cigar', 'cinch',
  // 337–352
  'cinema', 'circle', 'circuit', 'citizen', 'citrus', 'city', 'civic', 'civil', 'clad', 'claim',
  'clam', 'clamp', 'clan', 'clang', 'clap', 'clash',
  // 353–368
  'clasp', 'class', 'clause', 'claw', 'clay', 'clean', 'clear', 'cleat', 'cleft', 'clench',
  'clerk', 'clever', 'click', 'client', 'cliff', 'climate',
  // 369–384
  'climb', 'cling', 'clink', 'clip', 'cloak', 'clock', 'clod', 'clog', 'clone', 'close',
  'closet', 'cloth', 'cloud', 'clout', 'clover', 'clown',
  // 385–400
  'club', 'cluck', 'clue', 'clump', 'clumsy', 'clunk', 'cluster', 'clutch', 'coach', 'coal',
  'coast', 'coat', 'coax', 'cobble', 'cobra', 'coconut',
  // 401–416
  'cocoon', 'cod', 'code', 'coffee', 'coffin', 'coil', 'coin', 'coke', 'cola', 'cold',
  'collar', 'college', 'colony', 'color', 'colt', 'column',
  // 417–432
  'comb', 'combat', 'combine', 'comedy', 'comet', 'comfy', 'comic', 'comma', 'command', 'comment',
  'commit', 'common', 'compact', 'company', 'compare', 'compass',
  // 433–448
  'compel', 'compile', 'comply', 'compose', 'compost', 'compute', 'concave', 'conceal', 'concede', 'concert',
  'conch', 'concise', 'concrete', 'condemn', 'condense', 'condor',
  // 449–464
  'conduct', 'cone', 'confess', 'confide', 'confine', 'confirm', 'conform', 'confront', 'confuse', 'conifer',
  'connect', 'consent', 'conserve', 'console', 'conspire', 'constant',
  // 465–480
  'consult', 'consume', 'contact', 'contain', 'content', 'contest', 'context', 'contour', 'contract', 'contrast',
  'control', 'convene', 'convert', 'convex', 'convey', 'convict',
  // 481–496
  'convince', 'convoy', 'cook', 'cookie', 'cool', 'coop', 'copper', 'copy', 'coral', 'cord',
  'cordial', 'core', 'cork', 'corn', 'corner', 'cornet',
  // 497–512
  'corona', 'corps', 'corral', 'correct', 'corrode', 'cosine', 'cosmic', 'cosmos', 'cost', 'costume',
  'cottage', 'cotton', 'couch', 'cougar', 'cough', 'could'
];
